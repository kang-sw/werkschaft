package wscodeindex

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/odvcencio/gotreesitter"
	grammarruntime "github.com/odvcencio/gotreesitter/grammars/wsruntime"
)

// Verified grammar bytes reach the runtime through its embedded loader, the
// only exported path that applies both the post-decode table repairs
// (no-lookahead lex modes, reserved words, optional-chain and collapsed-leaf
// symbols, reduce-chain hints) and the runtime profile certified for the
// blob's SHA-256. grammarruntime.LoadLanguage skips the repairs and
// DecodeAndCertifyLanguageBlob skips the profile, and the vendored module
// must stay byte-identical to upstream, so the fix lives here.
//
// The embedded cache and the catalog are process-global and keyed by
// "<name>.bin", while grammarLoader keys languages by (name, localDir,
// cacheDir). So every non-SQL load is serialized under grammarRuntime.load and
// unloaded from the embedded cache before the lock is released: the
// grammarLoader LRU stays the only owner of decoded languages, and concurrent
// loaders of the same name from different bytes never observe each other's
// blob. The one exception is the runtime's own process-global intern pools,
// which compaction fills and nothing purges; they are capped upstream
// (language_compact.go) and the upstream embedded path shares them.
//
// SQL residency is the other exception. Its external scanner re-fetches the language during
// every scan (SqlLanguage -> "sql.bin"), outside any lock, so sql.bin and its
// bytes stay resident while any SQL lease is held: one per grammarLoader LRU
// entry and one per handed-out language until its holder releases it.

const (
	// grammarBlobDirEnv makes the runtime prefer an unverified directory of
	// blobs over the registered bytes (grammargen_blob_override.go). The code
	// index refuses to load any grammar while it is set.
	grammarBlobDirEnv = "GOTREESITTER_GRAMMARGEN_BLOB_DIR"
	sqlGrammarName    = "sql"
	sqlGrammarFile    = sqlGrammarName + ".bin"
)

var (
	errGrammarBlobDirOverride = errors.New(grammarBlobDirEnv + " is set; the code index loads no grammar while it overrides verified Core98 blobs")
	errGrammarSQLBusy         = errors.New("another SQL grammar blob is in use; retry after it is released")
)

// servedGrammarBlob is one blob the catalog reader answers for.
type servedGrammarBlob struct {
	file string
	data []byte
}

var grammarRuntime struct {
	// load serializes non-SQL register + Language + unload steps.
	load sync.Mutex
	// pending and sql are read by the catalog reader, which runs inside
	// Language while load or sqlMu is held and from SQL scans with no lock
	// held, so they are atomics rather than state under either mutex.
	pending atomic.Pointer[servedGrammarBlob]
	sql     atomic.Pointer[servedGrammarBlob]

	// sqlMu guards the SQL residency below. Lock order: grammarLoader.mu,
	// then sqlMu, then the runtime's own cache lock.
	sqlMu   sync.Mutex
	sqlRefs int
	sqlSum  [sha256.Size]byte
	sqlLang *gotreesitter.Language
}

// The catalog takes precedence over RegisterBlob providers, and nothing else
// registers one. A nil canonical mapping keeps the runtime's lowercased name,
// which is the key of its runtime profiles and scanners.
func init() { grammarruntime.RegisterCatalog(readServedGrammarBlob, nil) }

// readServedGrammarBlob serves only the bytes of the load in flight and the
// resident SQL bytes; any other name is not registered.
func readServedGrammarBlob(file string) ([]byte, func(), error) {
	if b := grammarRuntime.pending.Load(); b != nil && b.file == file {
		return b.data, nil, nil
	}
	if file == sqlGrammarFile {
		if b := grammarRuntime.sql.Load(); b != nil {
			return b.data, nil, nil
		}
	}
	return nil, nil, fmt.Errorf("grammar blob %q is not registered", file)
}

// grammarLoadRefused reports a refusal that is neither a decode defect nor a
// cache fault: no miss is recorded, no fetch starts, and the next request
// retries.
func grammarLoadRefused(err error) bool {
	return errors.Is(err, errGrammarSQLBusy) || errors.Is(err, errGrammarBlobDirOverride)
}

// grammarBlobDirOverridden mirrors the runtime's own check of the override
// variable: a whitespace-only value is ignored.
func grammarBlobDirOverridden() bool {
	return strings.TrimSpace(os.Getenv(grammarBlobDirEnv)) != ""
}

func noRelease() {}

// loadGrammarLanguage decodes verified bytes through the runtime's embedded
// loader and turns decoder panics into errors. release is non-nil on success;
// for SQL it drops the residency lease the load took, and the caller must call
// it once the language is no longer used. Other grammars return a no-op.
func loadGrammarLanguage(name string, data []byte) (lang *gotreesitter.Language, release func(), err error) {
	if grammarBlobDirOverridden() {
		return nil, nil, errGrammarBlobDirOverride
	}
	if name == sqlGrammarName {
		return loadSQLGrammar(data)
	}
	file := name + ".bin"
	rt := &grammarRuntime
	rt.load.Lock()
	defer rt.load.Unlock()
	rt.pending.Store(&servedGrammarBlob{file: file, data: data})
	lang, err = runtimeLanguage(name)
	// Language and parsers already built stay valid after the unload; a
	// failed entry's sync.Once is dropped with it.
	grammarruntime.UnloadEmbeddedLanguage(file)
	rt.pending.Store(nil)
	if err != nil {
		return nil, nil, err
	}
	return lang, noRelease, nil
}

// loadSQLGrammar returns the resident SQL language with one more lease, or
// decodes data into the embedded cache when no lease is held. A second,
// different SQL blob is refused while one is resident, so no scan ever sees
// another blob's language.
func loadSQLGrammar(data []byte) (*gotreesitter.Language, func(), error) {
	sum := sha256.Sum256(data)
	rt := &grammarRuntime
	rt.sqlMu.Lock()
	defer rt.sqlMu.Unlock()
	if rt.sqlRefs > 0 {
		if rt.sqlSum != sum {
			return nil, nil, errGrammarSQLBusy
		}
		rt.sqlRefs++
		return rt.sqlLang, sqlReleaser(), nil
	}
	rt.sql.Store(&servedGrammarBlob{file: sqlGrammarFile, data: data})
	lang, err := runtimeLanguage(sqlGrammarName)
	if err != nil {
		grammarruntime.UnloadEmbeddedLanguage(sqlGrammarFile)
		rt.sql.Store(nil)
		return nil, nil, err
	}
	rt.sqlRefs, rt.sqlSum, rt.sqlLang = 1, sum, lang
	return lang, sqlReleaser(), nil
}

// retainSQLGrammar adds a lease for a holder of an existing one, such as an
// LRU entry handing its language out. The caller holds a live lease, so
// sqlRefs > 0; were it not, no lease is added (a later SQL scan then fails
// inside extract's recover) rather than resurrecting an unloaded entry.
func retainSQLGrammar() func() {
	rt := &grammarRuntime
	rt.sqlMu.Lock()
	defer rt.sqlMu.Unlock()
	if rt.sqlRefs <= 0 {
		return noRelease
	}
	rt.sqlRefs++
	return sqlReleaser()
}

// sqlReleaser returns an idempotent release of one SQL lease. The last
// release unloads sql.bin and stops serving its bytes.
func sqlReleaser() func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			rt := &grammarRuntime
			rt.sqlMu.Lock()
			defer rt.sqlMu.Unlock()
			if rt.sqlRefs--; rt.sqlRefs > 0 {
				return
			}
			grammarruntime.UnloadEmbeddedLanguage(sqlGrammarFile)
			rt.sql.Store(nil)
			rt.sqlRefs, rt.sqlSum, rt.sqlLang = 0, [sha256.Size]byte{}, nil
		})
	}
}

// runtimeLanguage reads the served blob through the embedded loader, which
// panics on a decode failure.
func runtimeLanguage(name string) (lang *gotreesitter.Language, err error) {
	defer func() {
		if r := recover(); r != nil {
			lang, err = nil, fmt.Errorf("load grammar %s: panic: %v", name, r)
		}
	}()
	lang = grammarruntime.Language(name)
	if lang == nil {
		err = fmt.Errorf("load grammar %s: no language", name)
	}
	return lang, err
}
