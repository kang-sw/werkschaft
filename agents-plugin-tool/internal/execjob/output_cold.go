package execjob

import "time"

// Cold output storage contract.
//
// A hosted job's combined output is cut into fixed slots of coldChunkBytes
// combined bytes: slot k covers combined offsets [k*coldChunkBytes,
// (k+1)*coldChunkBytes). A chunk is the retained bytes of one slot, stored as
// arrival-ordered records that keep their stream tag and absolute combined
// and per-stream offsets. Because slot boundaries are fixed, re-sealing a
// slot (a late append, a terminal partial chunk, a restart resume) always
// lands on the same (job, start) key, so every put is an idempotent upsert.
//
// Per job, the first coldHeadChunks slots are pinned (the head) and at most
// coldTailChunks later slots are kept (the rolling tail); slots between them
// are dropped, leaving an omitted middle that readers report as a gap.
const (
	coldChunkBytes = 128 << 10 // uncompressed combined bytes per slot
	coldHeadChunks = 64        // pinned head slots: first 8 MiB
	coldTailChunks = 192       // rolling tail slots: latest 24 MiB

	hostedRAMBytes   = 500 << 20 // RAM LRU ceiling over resident chunk payloads
	hostedRAMIdleTTL = time.Hour // resident data idle this long leaves RAM

	coldQueueBytes   = 16 << 20               // queued + in-flight uncompressed chunk bytes
	coldDiskBytes    = 512 << 20              // exec-output.db footprint that triggers reclaim
	coldDiskLowWater = coldDiskBytes / 10 * 9 // reclaim target
	hostedHistoryTTL = 14 * 24 * time.Hour    // finished-job and cold-output age limit

	// coldTouchInterval throttles explicit non-resident reads refreshing a
	// job's last_access_at (TouchJobs) to once per job per interval.
	coldTouchInterval = 10 * time.Minute

	// searchLineFragment bounds the bytes one streaming search holds for a
	// single line; a longer line is matched as consecutive fragments under
	// the same absolute line number.
	searchLineFragment = hostedJobBytes
)

// ChunkRecord is one arrival-ordered run of one stream's bytes inside a
// chunk. Every record belongs to the combined stream and to Stream.
type ChunkRecord struct {
	Stream Stream // StreamStdout or StreamStderr
	CStart int64  // absolute combined offset of Data[0]
	SStart int64  // absolute offset of Data[0] in Stream
	Data   []byte
}

// ChunkJump is a holder-replay gap inside a chunk: just before the next
// record, offsets moved from From to To (indexed by Stream). A stream with
// From[s] < To[s] has the hole [From[s], To[s]); From[s] == To[s] means that
// stream did not jump.
type ChunkJump struct {
	From  [streamCount]int64
	To    [streamCount]int64
	Lines [streamCount]int64 // cumulative job newline counts at To (gaps count none)
}

// ChunkKey names one stored chunk.
type ChunkKey struct {
	Job   string
	Start int64 // slot start: a multiple of coldChunkBytes
}

// ChunkMeta describes one chunk without its payload. All [streamCount]
// arrays are indexed by Stream (combined, stdout, stderr).
type ChunkMeta struct {
	ChunkKey
	// First[s] is the stream offset of the chunk's first retained byte of
	// s; End[s] is the offset just past its last one. A stream with no bytes
	// in the chunk has First[s] == End[s] (its offset at that point).
	First [streamCount]int64
	End   [streamCount]int64
	Jumps []ChunkJump // in record order; empty for a gapless chunk
	// LineStart[s] counts the newlines of s retained before First[s] since
	// the job started (bytes of holder-replay gaps count none, f70eacba75);
	// LineCount[s] counts the newlines of s inside the chunk.
	LineStart      [streamCount]int64
	LineCount      [streamCount]int64
	PinnedHead     bool  // Start < coldHeadChunks*coldChunkBytes
	CreatedAt      int64 // unix millis of the first put
	LastAccessAt   int64 // unix millis of the last put or touch
	CompressedSize int64 // stored payload bytes
	Size           int64 // uncompressed record data bytes
}

// ColdChunk is a chunk with its decoded records.
type ColdChunk struct {
	Meta    ChunkMeta
	Records []ChunkRecord // combined order; CStart strictly increasing
}

// ColdGCPolicy is one reclaim pass's input. Maps are snapshots taken by the
// caller when it scheduled the pass; the store only reads them.
type ColdGCPolicy struct {
	// Live, when non-nil, holds every job ID that still has an
	// exec-jobs.db row; chunks of any other job are orphans and go first.
	Live map[string]struct{}
	// Running holds the job IDs still running: their chunks are never
	// removed by TTL or whole-job eviction, their pinned head never at all,
	// and their rolling chunks only oldest-first after every terminal job.
	Running map[string]struct{}
	Now     time.Time
	// TTL removes terminal jobs whose newest chunk LastAccessAt is older
	// than Now-TTL; <= 0 disables.
	TTL time.Duration
	// Cap triggers reclaim when the footprint exceeds it; reclaim stops at
	// or below LowWater. Cap <= 0 disables capacity reclaim.
	Cap      int64
	LowWater int64
}

// ColdGCResult reports what a pass removed so RAM descriptors can follow.
type ColdGCResult struct {
	DroppedJobs   []string   // jobs whose chunks were all removed (orphan, TTL, capacity)
	DroppedChunks []ChunkKey // single rolling chunks of running jobs removed for capacity
	Footprint     int64      // main DB plus WAL bytes after checkpoint and vacuum
	OverCap       bool       // still above Cap: only protected chunks remain
}

// ColdOutputStore persists sealed output chunks outside exec-jobs.db. The
// hosted runtime calls it from one background writer goroutine for writes
// and from reader goroutines for ChunkMetas/LoadChunk, never while holding
// Hosted.mu or OutputRings.mu. Implementations must be safe for that
// concurrent use.
type ColdOutputStore interface {
	// PutChunks gzip-compresses and upserts each chunk under its key in one
	// transaction, replacing any stored chunk with the same key and keeping
	// the stored CreatedAt. Meta's CompressedSize and LastAccessAt are set
	// by the store.
	PutChunks(chunks []ColdChunk) error
	// DeleteChunk removes one chunk by key (a point delete on the primary
	// key); a missing chunk is not an error.
	DeleteChunk(key ChunkKey) error
	// DeleteJobs removes every chunk of the given jobs.
	DeleteJobs(jobs []string) error
	// ChunkMetas returns a job's chunk metadata ordered by Start, without
	// reading payloads.
	ChunkMetas(job string) ([]ChunkMeta, error)
	// LoadChunk reads and decodes one chunk; ok is false when it is absent.
	LoadChunk(key ChunkKey) (chunk ColdChunk, ok bool, err error)
	// TouchJobs sets LastAccessAt of every chunk of the given jobs to at
	// (unix millis).
	TouchJobs(jobs []string, at int64) error
	// GC runs one reclaim pass: orphans, TTL, then capacity (least recently
	// accessed terminal jobs whole, then running jobs' oldest rolling
	// chunks), followed by a WAL checkpoint and incremental vacuum.
	GC(policy ColdGCPolicy) (ColdGCResult, error)
	// Close releases the database handle.
	Close() error
}
