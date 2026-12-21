package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wschat"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsext"
	"github.com/kang-sw/devenv/internal/wsmailarchive"
)

// extensionSourceCache holds the most recently fetched extension marketplace
// source bundle in memory for up to companionSourceCacheTTL (10m) so an
// install click after Browse needs no second download. Any temporary git clone
// directory is cleaned up on replacement, TTL expiry, or daemon shutdown.
type extensionSourceCache struct {
	mu      sync.Mutex
	entry   *extensionSourceBundle
	fetched time.Time
	timer   *time.Timer
}

func (c *extensionSourceCache) peek(source string, now time.Time) (*extensionSourceBundle, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entry == nil || c.entry.origin.Source != source || now.Sub(c.fetched) >= companionSourceCacheTTL {
		return nil, false
	}
	if !c.entry.Retain() {
		return nil, false
	}
	return c.entry, true
}

func (c *extensionSourceCache) put(bundle *extensionSourceBundle, now time.Time) {
	c.mu.Lock()
	old := c.entry
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.entry = bundle
	c.fetched = now
	if bundle != nil {
		c.timer = time.AfterFunc(companionSourceCacheTTL, func() { c.expire(bundle) })
	}
	c.mu.Unlock()
	if old != nil && old != bundle {
		old.Close()
	}
}

// expire is shared by the timer and deterministic expiry tests.
func (c *extensionSourceCache) expire(bundle *extensionSourceBundle) {
	c.mu.Lock()
	var expired *extensionSourceBundle
	if c.entry == bundle {
		expired = c.entry
		c.entry = nil
		if c.timer != nil {
			c.timer.Stop()
		}
		c.timer = nil
	}
	c.mu.Unlock()
	if expired != nil {
		expired.Close()
	}
}

func (c *extensionSourceCache) close() {
	c.mu.Lock()
	old := c.entry
	c.entry = nil
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.mu.Unlock()
	if old != nil {
		old.Close()
	}
}

// extensionCredStore returns the daemon's concrete *wscred.Store when wired.
func (d *Daemon) extensionCredStore() *wscred.Store {
	if store, ok := d.credentials.(*wscred.Store); ok {
		return store
	}
	return nil
}

// extensionSourcesRaw reads the raw whitespace-separated dashboard.extension_sources
// value from global wsconfig without requiring a full config catalog load.
func (d *Daemon) extensionSourcesRaw() string {
	raw, _ := wsconfig.GlobalOverride(d.companionOptions(), ExtensionSourcesKey)
	return raw
}

// openExtMailArchive opens the dedicated local mail archive exactly once at
// startup. The dashboard.ext_mail_archive_db_path override is read once from
// the global config only (wsconfig.GlobalOverride; the key is registered
// GlobalOnly, so project/session values never apply) and takes effect at the
// next daemon start. A non-blank override must be an absolute path; anything
// else — a relative override, a corrupt or foreign file at the target, an
// open failure — disables only the mail archive: the diagnostic is logged and
// kept for the stats endpoint, chat and the rest of the extension host keep
// running, and mail ingestion fails closed through the archive batch hook.
// The daemon never copies an existing archive automatically.
func (d *Daemon) openExtMailArchive(logw io.Writer) {
	raw, _ := wsconfig.GlobalOverride(d.companionOptions(), ExtMailArchiveDBPathKey)
	d.extMailArchiveOverride = raw
	if strings.TrimSpace(raw) != "" && !filepath.IsAbs(raw) {
		d.extMailArchiveErr = fmt.Sprintf("%s must be an absolute path", ExtMailArchiveDBPathKey)
		fmt.Fprintf(logw, "dashboard: mail archive unavailable: %s (chat continues; mail ingestion fails closed)\n", d.extMailArchiveErr)
		return
	}
	store, err := wsmailarchive.Open(d.dir, raw)
	if err != nil {
		d.extMailArchiveErr = err.Error()
		fmt.Fprintf(logw, "dashboard: mail archive unavailable: %v (chat continues; mail ingestion fails closed)\n", err)
		return
	}
	d.extMailArchive = store
	fmt.Fprintf(logw, "dashboard: mail archive ready: %s\n", store.Path())
}

// openExtensions initializes the daemon-owned extension SQLite cache, Type 5
// blob store, in-memory ephemeral bus, persistent state store, and per-plugin
// ws-ext/v1 Supervisor under dashboard.lock.
//
// If ext-cache.sqlite fails to open (for example, ErrCacheNewerSchema from a
// newer binary), only the extension cache is disabled; the daemon and the rest
// of the extension host continue operating normally.
func (d *Daemon) openExtensions(logw io.Writer) {
	if logw == nil {
		logw = io.Discard
	}
	credStore := d.extensionCredStore()
	d.extensions.CredStore = credStore

	cache, err := wsext.OpenCache(d.dir, wsext.CacheOptions{
		Logf: func(format string, args ...any) {
			fmt.Fprintf(logw, "dashboard: ext-cache: "+format+"\n", args...)
		},
	})
	if err != nil {
		d.extCache = nil
		d.extCacheErr = err.Error()
		fmt.Fprintf(logw, "dashboard: ext-cache disabled: %v\n", err)
	} else {
		d.extCache = cache
		d.extCacheErr = ""
	}

	blobs, err := wsext.NewBlobStore(d.dir, wsext.BlobStoreOptions{
		Cache: d.extCache,
	})
	if err != nil {
		fmt.Fprintf(logw, "dashboard: ext-blobs disabled: %v\n", err)
	} else {
		d.extBlobs = blobs
		d.extBlobs.StartSweeper(time.Minute)
	}

	d.extEphemeral = wsext.NewEphemeralBus(nil)

	stateStore, err := wsext.OpenStateStore(d.companionOptions())
	if err != nil {
		fmt.Fprintf(logw, "dashboard: ext-state unavailable: %v\n", err)
		return
	}
	d.extState = stateStore

	d.openExtMailArchive(logw)

	// Read the installed snapshot once. A missing, unreadable, or empty state
	// deliberately disables orphan deletion, preserving host-authored state.
	if d.extCache != nil {
		var installedIDs []string
		states, stateErr := stateStore.List()
		if stateErr != nil {
			fmt.Fprintf(logw, "dashboard: chat orphan purge skipped: %v\n", stateErr)
		} else {
			for id := range states {
				installedIDs = append(installedIDs, id)
			}
		}
		// RegisterWithMailArchive installs the copy-on-upsert mail hook before
		// any adapter syncs. It registers even with a nil archive: chat keeps
		// working while every mail record fails closed (no acknowledgement,
		// no cursor advance) instead of silently skipping the durable copy.
		if err := wschat.RegisterWithMailArchive(context.Background(), d.extCache, installedIDs, func(format string, args ...any) { fmt.Fprintf(logw, "dashboard: chat: "+format+"\n", args...) }, d.extChatEvents.publish, d.extMailArchive, d.extBlobs); err != nil {
			// Do not start adapters when their chat writes could miss projection.
			fmt.Fprintf(logw, "dashboard: chat projection unavailable: %v\n", err)
			return
		}
	}

	supOpts := wsext.SupervisorOptions{
		StateStore: stateStore,
		CredStore:  credStore,
		Cache:      d.extCache,
		Blobs:      d.extBlobs,
		// The same store backs staging negotiation, copy-on-upsert ingest,
		// federated search and the archive endpoints. Staging defaults to
		// <state-dir>/mail-archive-staging.
		MailArchive:           d.extMailArchive,
		MailArchiveStagingDir: filepath.Join(d.dir, wsext.MailArchiveStagingDirName),
		Ephemeral:             d.extEphemeral,
		BeforeStart: func(spec wsext.PluginSpec) (wsext.PluginSpec, error) {
			return d.extensions.RefreshLocalSpecForStart(d.companionOptions(), spec)
		},
		OnStatus: func(snap wsext.PluginSnapshot) {
			d.extChatEvents.publish(snap.PluginID, []wsext.ProjectionEvent{{Kind: "plugin.status", Payload: snap}})
		},
		OnLog: func(entry wsext.LogEntry) {
			fmt.Fprintf(logw, "extension[%s] %s (%s): %s\n", entry.PluginID, entry.Level, entry.Source, entry.Message)
		},
	}
	sup, err := wsext.NewSupervisor(supOpts)
	if err != nil && d.extMailArchive != nil {
		// Staging-directory init is the only failure NewSupervisor can add
		// beyond its pre-checked options. Isolate it to mail streaming:
		// retry without the archive capability (chat continues; oversized
		// mail payloads then fail closed on the legacy path) instead of
		// losing the supervisor and chat service entirely.
		d.extMailStreamErr = err.Error()
		fmt.Fprintf(logw, "dashboard: mail archive streaming unavailable: %v (retrying supervisor without mail streaming; chat continues)\n", err)
		supOpts.MailArchive = nil
		supOpts.MailArchiveStagingDir = ""
		sup, err = wsext.NewSupervisor(supOpts)
	}
	if err != nil {
		fmt.Fprintf(logw, "dashboard: ext-supervisor unavailable: %v\n", err)
		return
	}
	d.extSupervisor = sup
	if d.extCache != nil {
		d.extChat = wschat.NewService(d.extCache, sup, d.extBlobs, wschat.Options{Publish: d.extChatEvents.publish, MailArchive: d.extMailArchive})
	}

	installed, scanErrs := d.extensions.Scan(d.companionOptions())
	for _, se := range scanErrs {
		fmt.Fprintf(logw, "dashboard: extension scan %s: %s\n", se.Path, se.Message)
	}
	for _, ext := range installed {
		d.rememberExtChatPlugin(ext.ID, ext.Manifest.Name)
		if _, err := d.extSupervisor.Register(ToExtensionPluginSpec(ext), false); err != nil {
			fmt.Fprintf(logw, "dashboard: register extension %s: %v\n", ext.ID, err)
		}
	}

	// The backfill runner is constructed and resumed only after the
	// supervisor, service, store and ingest hook are all registered, so no
	// fetch can race adapter startup: ResumeRunning revalidates durable
	// "running" rows snapshot-only and lazily initializes a folder's
	// adapter on its own fetch turn.
	if d.extChat != nil {
		d.extMailBackfill = wschat.NewMailBackfillRunner(d.extChat, d.extMailArchive, wschat.MailBackfillOptions{})
		if d.extMailArchive != nil {
			resumed, err := d.extMailBackfill.ResumeRunning(context.Background())
			if err != nil {
				fmt.Fprintf(logw, "dashboard: mail backfill resume: %v\n", err)
			} else if len(resumed) > 0 {
				fmt.Fprintf(logw, "dashboard: mail backfill resumed %d folder(s)\n", len(resumed))
			}
		}
	}
}

// logMailArchiveClose reports whether the single mail-archive.sqlite file
// may be moved alone. That guidance is verified only when every prior
// quiescence step succeeded (priorErr == nil: the backfill worker joined,
// the supervisor stopped, ext-cache closed) and the archive's own WAL
// checkpoint+close succeeded (archiveErr == nil). Any failure — an
// exhausted shutdown deadline included — retains the original file with
// its -wal/-shm sidecars instead of guiding a single-file copy.
func logMailArchiveClose(logw io.Writer, priorErr, archiveErr error) {
	if archiveErr != nil || priorErr != nil {
		err := errors.Join(priorErr, archiveErr)
		if archiveErr != nil {
			fmt.Fprintf(logw, "dashboard: mail archive close failed: %v (keep the original mail-archive.sqlite with its -wal/-shm sidecars together, reopen the original database, and retry; do not copy only the .sqlite file)\n", err)
		} else {
			fmt.Fprintf(logw, "dashboard: mail archive close not verified clean: %v (keep the original mail-archive.sqlite with its -wal/-shm sidecars together, reopen the original database, and retry; do not copy only the .sqlite file)\n", err)
		}
		return
	}
	fmt.Fprintf(logw, "dashboard: mail archive closed (WAL checkpoint verified; only the mail-archive.sqlite file needs to be moved to relocate)\n")
}

// closeExtensions stops all supervised extension adapters, halts the blob
// staging sweeper, cleans up any cached source clones, and closes
// ext-cache.sqlite cleanly before dashboard.lock is released.
func (d *Daemon) closeExtensions() {
	// Quiescence errors from the steps below (a backfill worker that did
	// not join before its deadline, a supervisor or ext-cache close
	// failure) are captured alongside the archive's own close result:
	// any of them voids the verified single-file relocation guidance,
	// but every close is still attempted in order.
	var quiescenceErr error
	// Quiesce backfill first: its worker may be mid-fetch (adapter RPCs
	// ingest through the supervisor/cache this teardown closes next).
	// Close cancels and joins the one worker; an interrupted page keeps
	// its last durable checkpoint for the next daemon's ResumeRunning.
	if d.extMailBackfill != nil {
		ctx, cancel := context.WithTimeout(context.Background(), shutdownDeadline)
		if err := d.extMailBackfill.Close(ctx); err != nil {
			quiescenceErr = errors.Join(quiescenceErr, err)
			fmt.Fprintf(d.log, "dashboard: mail backfill runner close: %v\n", err)
		}
		cancel()
		d.extMailBackfill = nil
	}
	d.extChatEvents.close()
	d.extChat = nil
	d.extSources.close()
	d.extPanels.clear()
	if d.extSupervisor != nil {
		ctx, cancel := context.WithTimeout(context.Background(), shutdownDeadline)
		if err := d.extSupervisor.Close(ctx); err != nil {
			quiescenceErr = errors.Join(quiescenceErr, err)
			fmt.Fprintf(d.log, "dashboard: ext-supervisor close: %v\n", err)
		}
		cancel()
		d.extSupervisor = nil
	}
	if d.extBlobs != nil {
		d.extBlobs.Close()
		d.extBlobs = nil
	}
	if d.extCache != nil {
		if err := d.extCache.Close(); err != nil {
			quiescenceErr = errors.Join(quiescenceErr, err)
			fmt.Fprintf(d.log, "dashboard: ext-cache close: %v\n", err)
		}
		d.extCache = nil
	}
	// Last, after every writer (backfill worker, adapters, ingest) has
	// been asked to stop: checkpoint the WAL, then close. Only a verified
	// clean close — no quiescence failure above and no archive failure —
	// makes the single .sqlite file safe to move alone; on any failure
	// retain the original file and its -wal/-shm sidecars together and
	// retry from the original.
	if d.extMailArchive != nil {
		archiveErr := d.extMailArchive.Close()
		if archiveErr != nil {
			d.extMailArchiveErr = archiveErr.Error()
		}
		logMailArchiveClose(d.log, quiescenceErr, archiveErr)
		d.extMailArchive = nil
	}
}

// ExtCache returns the daemon-owned SQLite WAL+FTS5 extension cache, or nil
// when disabled (for example after a newer schema_version refusal).
func (d *Daemon) ExtCache() *wsext.CacheStore { return d.extCache }

// ExtCacheError returns the diagnostic reason ext-cache.sqlite was disabled at
// startup, or empty when the cache is active.
func (d *Daemon) ExtCacheError() string { return d.extCacheErr }

// ExtBlobs returns the daemon-owned Type 5 blob store.
func (d *Daemon) ExtBlobs() *wsext.BlobStore { return d.extBlobs }

// ExtEphemeral returns the daemon-owned in-memory ephemeral event bus.
func (d *Daemon) ExtEphemeral() *wsext.EphemeralBus { return d.extEphemeral }

// ExtSupervisor returns the daemon-owned ws-ext/v1 plugin supervisor.
func (d *Daemon) ExtSupervisor() *wsext.Supervisor { return d.extSupervisor }

// ExtChat returns the common Chat/Mail domain service when its cache is active.
func (d *Daemon) ExtChat() *wschat.Service { return d.extChat }

// ExtMailArchive returns the daemon-owned local mail archive store, or nil
// when it failed to open at startup (see ExtMailArchiveError).
func (d *Daemon) ExtMailArchive() *wsmailarchive.Store { return d.extMailArchive }

// ExtMailArchiveError returns the startup diagnostic that disabled the mail
// archive, or empty when the archive is active.
func (d *Daemon) ExtMailArchiveError() string { return d.extMailArchiveErr }

// ExtMailBackfill returns the resumable mail backfill runner, or nil when
// chat itself is unavailable.
func (d *Daemon) ExtMailBackfill() *wschat.MailBackfillRunner { return d.extMailBackfill }
