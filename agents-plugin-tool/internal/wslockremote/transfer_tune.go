package wslockremote

import "time"

// Transfer directions keying adaptive state. Upload is controller->worker
// tar_push; download is worker->controller tar_pull. Each direction keeps its
// own EWMA so asymmetric links converge independently.
const (
	DirectionUpload   = "upload"
	DirectionDownload = "download"
)

// CompressionTier is one rung of the 4-tier adaptive ladder.
type CompressionTier int

const (
	TierOff     CompressionTier = 0 // uncompressed tar stream
	TierFastest CompressionTier = 1 // zstd SpeedFastest (~L1); cold start and idle reset
	TierDefault CompressionTier = 2 // zstd SpeedDefault (~L3)
	TierBetter  CompressionTier = 3 // zstd SpeedBetterCompression (~L6-7)
)

// Level returns the wire CodecLevel for a compressed tier, or "" for TierOff
// and out-of-range values.
func (t CompressionTier) Level() string {
	switch t {
	case TierFastest:
		return CompressionFastest
	case TierDefault:
		return CompressionDefault
	case TierBetter:
		return CompressionBetter
	}
	return ""
}

// TierForLevel maps a wire CodecLevel to its tier. Unknown non-empty levels
// from a newer peer degrade to TierFastest; "" is TierOff.
func TierForLevel(level string) CompressionTier {
	switch level {
	case "":
		return TierOff
	case CompressionDefault:
		return TierDefault
	case CompressionBetter:
		return TierBetter
	}
	return TierFastest
}

// Transfer sizing contract shared by both directions.
const (
	// DefaultWindow is the mux per-channel credit window for control, stdio,
	// and every transfer channel that did not negotiate a bulk window.
	DefaultWindow = 256 << 10
	// DefaultBulkWindow is the offered bulk transfer window.
	DefaultBulkWindow = 2 << 20
	// MaxBulkWindow caps any accepted bulk window (per-channel RAM bound).
	MaxBulkWindow = 4 << 20
	// CompressionFloorBytes: content below this is streamed uncompressed.
	CompressionFloorBytes = 64 << 10
	// PrecompressedDominance: when pre-compressed file bytes reach this share
	// of content bytes the stream is sent uncompressed.
	PrecompressedDominance = 0.80
	// QualifyingWireBytes: only samples at least this large update the EWMA.
	QualifyingWireBytes = 256 << 10
	// AdaptiveIdleTTL resets a (profile, direction) back to TierFastest.
	AdaptiveIdleTTL = 15 * time.Minute
	// AdaptiveAlpha is the EWMA smoothing factor.
	AdaptiveAlpha = 0.3
	// zstdWindowSize bounds encoder history; decoders accept up to
	// MaxBulkWindow so a future 4 MiB sender stays decodable.
	zstdWindowSize = 2 << 20
)

// TransferTuner picks the compression tier for a transfer and absorbs its
// sender-side measurement. Implementations must be safe for concurrent use.
// Observe ignores non-qualifying samples (WireBytes < QualifyingWireBytes);
// compressed reports whether the stream was zstd so ratio signals are only
// learned from compressed samples.
type TransferTuner interface {
	Tier(direction string) CompressionTier
	Observe(direction string, s TransferStats, compressed bool)
}

// StaticTuner always returns one tier and ignores samples (manual overrides).
type StaticTuner CompressionTier

func (t StaticTuner) Tier(string) CompressionTier       { return CompressionTier(t) }
func (StaticTuner) Observe(string, TransferStats, bool) {}

// TunerFor resolves a profile compression setting. CompressionAuto (or "")
// uses adaptive, falling back to StaticTuner(TierFastest) when adaptive is
// nil; fixed levels and CompressionOff ignore adaptive. Unknown values (a
// newer config read leniently) behave like auto.
func TunerFor(compression string, adaptive TransferTuner) TransferTuner {
	switch compression {
	case CompressionOff:
		return StaticTuner(TierOff)
	case CompressionFastest:
		return StaticTuner(TierFastest)
	case CompressionDefault:
		return StaticTuner(TierDefault)
	case CompressionBetter:
		return StaticTuner(TierBetter)
	}
	if adaptive == nil {
		return StaticTuner(TierFastest)
	}
	return adaptive
}
