package wsdashboard

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

const (
	openRouterDefaultDebounce = 10 * time.Minute
	openRouterUsageSource     = "via OpenRouter"
)

type openRouterUsageStore interface {
	OpenRouterUsageMeta() (configured bool, masked string, rejected bool, generation uint64)
	ProbeOpenRouterUsage(ctx context.Context) (wscred.OpenRouterUsageSnapshot, error)
}

// openRouterUsageView carries the additive OpenRouter hybrid metrics projected
// on /rail/usage. Unavailable fields are omitted cleanly.
type openRouterUsageView struct {
	TotalCredits      *float64            `json:"totalCredits,omitempty"`
	TotalUsage        *float64            `json:"totalUsage,omitempty"`
	Balance           *float64            `json:"balance,omitempty"`
	Limit             *float64            `json:"limit,omitempty"`
	LimitRemaining    *float64            `json:"limitRemaining,omitempty"`
	LimitReset        string              `json:"limitReset,omitempty"`
	ResetsAt          string              `json:"resetsAt,omitempty"`
	Usage             *float64            `json:"usage,omitempty"`
	UsageDaily        *float64            `json:"usageDaily,omitempty"`
	UsageWeekly       *float64            `json:"usageWeekly,omitempty"`
	UsageMonthly      *float64            `json:"usageMonthly,omitempty"`
	IsFreeTier        bool                `json:"isFreeTier,omitempty"`
	CreditsRestricted bool                `json:"creditsRestricted,omitempty"`
	TotalInputTokens  int64               `json:"totalInputTokens,omitempty"`
	TotalOutputTokens int64               `json:"totalOutputTokens,omitempty"`
	TotalCostUSD      float64             `json:"totalCostUsd,omitempty"`
	Models            []werkModelUsageRow `json:"models,omitempty"`
}

func (s *planUsageStore) openRouterStore() openRouterUsageStore {
	if s == nil || s.credentials == nil {
		return nil
	}
	store, _ := s.credentials.(openRouterUsageStore)
	return store
}

func (s *planUsageStore) openRouterDebounceInterval() time.Duration {
	if s != nil && s.openRouterDebounce > 0 {
		return s.openRouterDebounce
	}
	return openRouterDefaultDebounce
}

func (s *planUsageStore) resetOpenRouterLocked() {
	s.openRouterSnap = nil
	s.openRouterStatus = ""
	s.openRouterLastProbe = time.Time{}
	s.openRouterPrevCredits = 0
	s.openRouterHasPrevCred = false
}

// refreshOpenRouter triggers a single debounced background /api/v1/key +
// /api/v1/credits probe when an OpenRouter key is configured. It never blocks
// /rail/usage reads and is debounced to at most once per 10 minutes by default.
func (s *planUsageStore) refreshOpenRouter() {
	if _, ok := s.openRouterFingerprintStore(); ok {
		if meta, ok := s.credentials.(openRouterMetaStore); ok {
			if s.refreshOpenRouterKeyed(meta) {
				return
			}
		}
	}
	store := s.openRouterStore()
	if store == nil {
		return
	}
	s.refreshOpenRouterLegacy(store)
}

// refreshOpenRouterLegacy preserves the original singleton-table probe path for
// credential stores without the fingerprint interface.
func (s *planUsageStore) refreshOpenRouterLegacy(store openRouterUsageStore) {
	configured, _, rejected, gen := store.OpenRouterUsageMeta()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if !configured {
		s.resetOpenRouterLocked()
		s.openRouterGen = gen
		s.mu.Unlock()
		return
	}
	if gen != s.openRouterGen {
		s.resetOpenRouterLocked()
		s.openRouterGen = gen
	}
	if rejected {
		s.openRouterStatus = "key rejected"
		s.mu.Unlock()
		return
	}
	now := s.nowTime()
	if s.openRouterProbing {
		s.mu.Unlock()
		return
	}
	if !s.openRouterLastProbe.IsZero() && now.Sub(s.openRouterLastProbe) < s.openRouterDebounceInterval() {
		s.mu.Unlock()
		return
	}
	parentCtx := s.lifetimeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	s.openRouterProbing = true
	s.probes.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.probes.Done()
		defer func() {
			s.mu.Lock()
			s.openRouterProbing = false
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
		defer cancel()
		snap, err := store.ProbeOpenRouterUsage(ctx)
		_, _, _, latestGen := store.OpenRouterUsageMeta()

		var (
			persistMeta   *wsmeta.Store
			persistBucket wsmeta.OpenRouterBalanceBucket
			persistPrune  int64
			shouldPersist bool
		)

		s.mu.Lock()
		if s.closed || latestGen != gen || s.openRouterGen != gen {
			s.mu.Unlock()
			return
		}
		now := s.nowTime()
		s.openRouterLastProbe = now
		switch {
		case err == nil:
			cp := snap
			staleSnap := s.openRouterSnap != nil && s.openRouterSnap.AsOf > 0 && cp.AsOf > 0 && cp.AsOf < s.openRouterSnap.AsOf
			if !staleSnap {
				s.openRouterSnap = &cp
			}
			s.openRouterStatus = ""
			if c := cp.Credits; c != nil {
				tc := c.TotalCredits
				tu := c.TotalUsage
				bal := tc - tu
				if !math.IsNaN(tc) && !math.IsInf(tc, 0) &&
					!math.IsNaN(tu) && !math.IsInf(tu, 0) &&
					!math.IsNaN(bal) && !math.IsInf(bal, 0) {
					asOf := cp.AsOf
					if asOf <= 0 {
						asOf = now.UnixMilli()
					}
					bucketStart := wsmeta.FloorWerkBucketStart(asOf)
					if bucketStart > 0 {
						if s.openRouterBuckets == nil {
							s.openRouterBuckets = map[int64]wsmeta.OpenRouterBalanceBucket{}
						}
						prev, existed := s.openRouterBuckets[bucketStart]
						if !existed || asOf >= prev.UpdatedAt {
							var topupDelta float64
							if s.openRouterHasPrevCred && tc > s.openRouterPrevCredits+1e-6 {
								topupDelta = tc - s.openRouterPrevCredits
							}
							s.openRouterPrevCredits = tc
							s.openRouterHasPrevCred = true

							next := wsmeta.OpenRouterBalanceBucket{
								BucketStart:  bucketStart,
								BalanceUSD:   bal,
								TotalCredits: tc,
								TotalUsage:   tu,
								TopupUSD:     prev.TopupUSD + topupDelta,
								UpdatedAt:    asOf,
							}
							changed := !existed ||
								math.Abs(next.BalanceUSD-prev.BalanceUSD) > 1e-9 ||
								math.Abs(next.TotalCredits-prev.TotalCredits) > 1e-9 ||
								math.Abs(next.TotalUsage-prev.TotalUsage) > 1e-9 ||
								math.Abs(next.TopupUSD-prev.TopupUSD) > 1e-9
							s.openRouterBuckets[bucketStart] = next
							pruneBefore := werkRetentionCutoffMs(now.UnixMilli())
							if pruneBefore > 0 {
								for bs := range s.openRouterBuckets {
									if bs < pruneBefore {
										delete(s.openRouterBuckets, bs)
									}
								}
							}
							if changed && s.meta != nil {
								persistMeta = s.meta
								persistBucket = next
								persistPrune = pruneBefore
								shouldPersist = true
							}
						}
					}
				}
			}
		case errors.Is(err, wscred.ErrOpenRouterKeyRejected):
			s.openRouterSnap = nil
			s.openRouterStatus = "key rejected"
		case errors.Is(err, wscred.ErrNotConfigured):
			s.resetOpenRouterLocked()
		default:
			if s.openRouterSnap == nil {
				s.openRouterStatus = "usage unavailable"
			}
		}
		s.mu.Unlock()

		if shouldPersist {
			_ = persistMeta.UpsertOpenRouterBalanceBucket(ctx, persistBucket, persistPrune)
		}
	}()
}

// openRouterEntryWithMetaLocked builds the additive OpenRouter usage card from
// RAM only (zero disk or network I/O) without nesting wscred locks under s.mu.
func (s *planUsageStore) openRouterEntryWithMetaLocked(configured bool, masked string, rejected bool, gen uint64, nowMs int64) (planUsageEntry, bool) {
	return s.openRouterEntryWithMetaLockedCutoff(configured, masked, rejected, gen, nowMs, nowMs)
}

func (s *planUsageStore) openRouterEntryWithMetaLockedCutoff(configured bool, masked string, rejected bool, gen uint64, nowMs, cutoff int64) (planUsageEntry, bool) {
	if gen != s.openRouterGen {
		s.resetOpenRouterLocked()
		s.openRouterGen = gen
		s.resetOpenRouterKeyedSharedForEntryLocked(gen)
	}
	models, totalIn, totalOut, totalCost, latestModelAt := s.werkModelRowsLocked(string(wscred.ProviderOpenRouter), false, "", false)
	if !configured && len(models) == 0 {
		return planUsageEntry{}, false
	}

	view := &openRouterUsageView{
		TotalInputTokens:  totalIn,
		TotalOutputTokens: totalOut,
		TotalCostUSD:      totalCost,
		Models:            models,
	}
	var asOf int64
	if s.openRouterSnap != nil && configured {
		asOf = s.openRouterSnap.AsOf
		view.CreditsRestricted = s.openRouterSnap.CreditsRestricted
		if c := s.openRouterSnap.Credits; c != nil {
			tc := c.TotalCredits
			tu := c.TotalUsage
			bal := tc - tu
			if !math.IsNaN(bal) && !math.IsInf(bal, 0) {
				view.TotalCredits = &tc
				view.TotalUsage = &tu
				view.Balance = &bal
			}
		}
		if k := s.openRouterSnap.Key; k != nil {
			view.Limit = k.Limit
			view.LimitRemaining = k.LimitRemaining
			view.LimitReset = k.LimitReset
			view.ResetsAt = k.ResetsAt
			view.Usage = k.Usage
			view.UsageDaily = k.UsageDaily
			view.UsageWeekly = k.UsageWeekly
			view.UsageMonthly = k.UsageMonthly
			view.IsFreeTier = k.IsFreeTier
		}
	}
	if latestModelAt > asOf {
		asOf = latestModelAt
	}
	status := s.openRouterStatus
	if rejected {
		status = "key rejected"
	} else if status == "" && s.openRouterSnap == nil && len(models) == 0 && !s.openRouterProbing {
		status = "usage unavailable"
	}
	entry := planUsageEntry{
		Harness:      string(wscred.ProviderOpenRouter),
		AccountLabel: masked,
		Source:       openRouterUsageSource,
		Status:       status,
		AsOf:         asOf,
		Windows:      []planUsageWindow{},
		OpenRouter:   view,
	}
	if k := s.openRouterKeyed; k != nil && configured && !rejected &&
		k.sharedConfig && !k.sharedRejected && k.sharedGen == gen && k.sharedFP != "" {
		entry.Group = openRouterSlotID(k.sharedFP)
		entry.Windows = s.openRouterQuotaWindowsLockedCutoff(k.sharedFP, nowMs, cutoff)
	}
	if s.openRouterProbing && s.openRouterSnap == nil && len(models) == 0 {
		entry.Pending = true
	}
	return entry, true
}
