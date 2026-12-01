package wsext

import "time"

// Lifecycle timing defaults fixed by ws-ext/v1.
const (
	DefaultInitializeTimeout      = 30 * time.Second
	DefaultPingInterval           = 30 * time.Second
	DefaultPingTimeout            = 10 * time.Second
	DefaultPingMissLimit          = 3
	DefaultShutdownDrainWindow    = 5 * time.Second
	DefaultOnDemandIdleStop       = 10 * time.Minute
	DefaultCrashBackoffInitial    = 1 * time.Second
	DefaultCrashBackoffMax        = 60 * time.Second
	DefaultCrashGiveUpCount       = 5
	DefaultCrashGiveUpWindow      = 10 * time.Minute
	DefaultEphemeralTTL           = 30 * time.Second
	MinEphemeralTTL               = 1 * time.Second
	MaxEphemeralTTL               = 5 * time.Minute
	DefaultBlobStagingTTL         = 15 * time.Minute
	DefaultReauthChallengeTimeout = 10 * time.Minute
)

// TimingConfig overrides lifecycle timing defaults (zero values fall back to
// the named ws-ext/v1 defaults). Primarily used by tests to exercise timers
// deterministically without waiting minutes.
type TimingConfig struct {
	InitializeTimeout      time.Duration
	PingInterval           time.Duration
	PingTimeout            time.Duration
	PingMissLimit          int
	ShutdownDrainWindow    time.Duration
	OnDemandIdleStop       time.Duration
	CrashBackoffInitial    time.Duration
	CrashBackoffMax        time.Duration
	CrashGiveUpCount       int
	CrashGiveUpWindow      time.Duration
	EphemeralTTL           time.Duration
	BlobStagingTTL         time.Duration
	ReauthChallengeTimeout time.Duration
}

// DefaultTimingConfig returns the canonical ws-ext/v1 lifecycle timings.
func DefaultTimingConfig() TimingConfig {
	return TimingConfig{
		InitializeTimeout:      DefaultInitializeTimeout,
		PingInterval:           DefaultPingInterval,
		PingTimeout:            DefaultPingTimeout,
		PingMissLimit:          DefaultPingMissLimit,
		ShutdownDrainWindow:    DefaultShutdownDrainWindow,
		OnDemandIdleStop:       DefaultOnDemandIdleStop,
		CrashBackoffInitial:    DefaultCrashBackoffInitial,
		CrashBackoffMax:        DefaultCrashBackoffMax,
		CrashGiveUpCount:       DefaultCrashGiveUpCount,
		CrashGiveUpWindow:      DefaultCrashGiveUpWindow,
		EphemeralTTL:           DefaultEphemeralTTL,
		BlobStagingTTL:         DefaultBlobStagingTTL,
		ReauthChallengeTimeout: DefaultReauthChallengeTimeout,
	}
}

func (c TimingConfig) withDefaults() TimingConfig {
	d := DefaultTimingConfig()
	if c.InitializeTimeout > 0 {
		d.InitializeTimeout = c.InitializeTimeout
	}
	if c.PingInterval > 0 {
		d.PingInterval = c.PingInterval
	}
	if c.PingTimeout > 0 {
		d.PingTimeout = c.PingTimeout
	}
	if c.PingMissLimit > 0 {
		d.PingMissLimit = c.PingMissLimit
	}
	if c.ShutdownDrainWindow > 0 {
		d.ShutdownDrainWindow = c.ShutdownDrainWindow
	}
	if c.OnDemandIdleStop > 0 {
		d.OnDemandIdleStop = c.OnDemandIdleStop
	}
	if c.CrashBackoffInitial > 0 {
		d.CrashBackoffInitial = c.CrashBackoffInitial
	}
	if c.CrashBackoffMax > 0 {
		d.CrashBackoffMax = c.CrashBackoffMax
	}
	if c.CrashGiveUpCount > 0 {
		d.CrashGiveUpCount = c.CrashGiveUpCount
	}
	if c.CrashGiveUpWindow > 0 {
		d.CrashGiveUpWindow = c.CrashGiveUpWindow
	}
	if c.EphemeralTTL > 0 {
		d.EphemeralTTL = c.EphemeralTTL
	}
	if c.BlobStagingTTL > 0 {
		d.BlobStagingTTL = c.BlobStagingTTL
	}
	if c.ReauthChallengeTimeout > 0 {
		d.ReauthChallengeTimeout = c.ReauthChallengeTimeout
	}
	return d
}

// CrashBackoff computes the exponential crash-restart delay for 1-based attempt
// (1 -> initial, 2 -> 2*initial, ..., capped at CrashBackoffMax).
func (c TimingConfig) CrashBackoff(attempt int) time.Duration {
	cfg := c.withDefaults()
	if attempt <= 1 {
		if cfg.CrashBackoffInitial > cfg.CrashBackoffMax {
			return cfg.CrashBackoffMax
		}
		return cfg.CrashBackoffInitial
	}
	delay := cfg.CrashBackoffInitial
	for i := 1; i < attempt; i++ {
		if delay >= cfg.CrashBackoffMax/2 {
			return cfg.CrashBackoffMax
		}
		delay *= 2
	}
	if delay > cfg.CrashBackoffMax {
		return cfg.CrashBackoffMax
	}
	return delay
}

// ClampEphemeralTTL clamps an event/ephemeral ttl_ms value to [1s, 5m],
// returning DefaultEphemeralTTL (30s) when ttlMs <= 0.
func ClampEphemeralTTL(ttlMs int64) time.Duration {
	if ttlMs <= 0 {
		return DefaultEphemeralTTL
	}
	d := time.Duration(ttlMs) * time.Millisecond
	if d < MinEphemeralTTL {
		return MinEphemeralTTL
	}
	if d > MaxEphemeralTTL {
		return MaxEphemeralTTL
	}
	return d
}
