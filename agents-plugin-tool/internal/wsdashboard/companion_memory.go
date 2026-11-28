package wsdashboard

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// CompanionMemory coordinates the Portable Soul store, lazy Local Episodes
// SQLite FTS5 store, and deterministic 2-layer secret/PII scrubber.
type CompanionMemory struct {
	stateDir string
	homeDir  string
	now      func() time.Time
	logf     func(format string, args ...any)

	soul *CompanionSoulStore

	epMu          sync.Mutex
	episodes      *CompanionEpisodesStore
	epClosed      bool
	epAbsentKnown bool
	epIdleWait    time.Duration
}

// NewCompanionMemory creates the daemon's companion memory coordinator.
// The Local Episodes SQLite handle is opened lazily on first memory access and
// held until Close() during daemon drain.
func NewCompanionMemory(stateDir, homeDir string, now func() time.Time, logf func(string, ...any)) *CompanionMemory {
	if now == nil {
		now = time.Now
	}
	return &CompanionMemory{
		stateDir: stateDir,
		homeDir:  homeDir,
		now:      now,
		logf:     logf,
		soul:     NewCompanionSoulStore(stateDir, homeDir, now),
	}
}

// Soul returns the underlying Portable Soul store.
func (m *CompanionMemory) Soul() *CompanionSoulStore {
	if m == nil {
		return nil
	}
	return m.soul
}

// Episodes opens (lazily, once) and returns the held Local Episodes SQLite store.
func (m *CompanionMemory) Episodes() (*CompanionEpisodesStore, error) {
	if m == nil {
		return nil, errors.New("companion memory unavailable")
	}
	m.epMu.Lock()
	defer m.epMu.Unlock()
	if m.epClosed {
		return nil, errCompanionEpisodesClosed
	}
	if m.episodes != nil {
		return m.episodes, nil
	}
	store, err := OpenCompanionEpisodes(m.stateDir, CompanionEpisodesOptions{
		Now:            m.now,
		Logf:           m.logf,
		CheckpointIdle: m.epIdleWait,
	})
	if err != nil {
		return nil, err
	}
	m.episodes = store
	m.epAbsentKnown = false
	return store, nil
}

// EpisodesIfPresent returns the held Local Episodes store when already open or
// when companion-episodes.sqlite already exists on disk. Unlike Episodes(), it
// never creates a new SQLite file on a read-only wake/recall, and caches
// absence in RAM so repeated warm wakes incur zero disk stat calls.
func (m *CompanionMemory) EpisodesIfPresent() (*CompanionEpisodesStore, bool, error) {
	if m == nil {
		return nil, false, nil
	}
	m.epMu.Lock()
	if m.epClosed {
		m.epMu.Unlock()
		return nil, false, errCompanionEpisodesClosed
	}
	if m.episodes != nil {
		ep := m.episodes
		m.epMu.Unlock()
		return ep, true, nil
	}
	if m.epAbsentKnown || strings.TrimSpace(m.stateDir) == "" {
		m.epMu.Unlock()
		return nil, false, nil
	}
	dbPath := filepath.Join(m.stateDir, companionEpisodesDBName)
	if _, err := os.Stat(dbPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			m.epAbsentKnown = true
			m.epMu.Unlock()
			return nil, false, nil
		}
		m.epMu.Unlock()
		return nil, false, err
	}
	m.epMu.Unlock()
	ep, err := m.Episodes()
	if err != nil {
		return nil, false, err
	}
	return ep, true, nil
}

// Close closes the held SQLite episodes handle (if opened) during daemon drain.
func (m *CompanionMemory) Close() error {
	if m == nil {
		return nil
	}
	m.epMu.Lock()
	m.epClosed = true
	ep := m.episodes
	m.episodes = nil
	m.epMu.Unlock()
	if ep != nil {
		return ep.Close()
	}
	return nil
}

// RememberSoulInput describes a candidate Portable Soul shard write.
type RememberSoulInput struct {
	SoulDir        string
	SoulID         string
	Kind           string
	Content        string
	Tags           []string
	ActiveProjects []string
	ProjectKey     string
	Source         string
}

// RememberSoulResult reports the guardrail outcome for RememberSoul.
type RememberSoulResult struct {
	Status   string            `json:"status"` // "saved" | "held_pending" | "downgraded_episode" | "rejected_secret"
	Entry    *SoulShardEntry   `json:"entry,omitempty"`
	Pending  *SoulPendingItem  `json:"pending,omitempty"`
	Episode  *CompanionEpisode `json:"episode,omitempty"`
	Findings []ScrubFinding    `json:"findings,omitempty"`
}

// RememberSoul runs the deterministic 2-layer scrubber before persisting:
//   - secret-like tokens/keys -> rejected outright and never persisted
//   - paths/emails/URLs -> held in soul_pending approval queue
//   - ticket stems / active project names -> downgraded to Local Episodes
//   - clean -> appended as a single JSONL line to log/YYYY-MM-<machine-id>.jsonl
func (m *CompanionMemory) RememberSoul(ctx context.Context, in RememberSoulInput) (RememberSoulResult, error) {
	scrub := ScrubSoulContent(in.Content, in.ActiveProjects)
	switch scrub.Action {
	case ScrubRejectSecret:
		return RememberSoulResult{
			Status:   "rejected_secret",
			Findings: scrub.Findings,
		}, nil
	case ScrubHoldPending:
		ep, err := m.Episodes()
		if err != nil {
			return RememberSoulResult{}, err
		}
		soulID, err := ResolveSoulID(in.SoulID)
		if err != nil {
			return RememberSoulResult{}, err
		}
		pending, err := ep.AddPending(ctx, SoulPendingInput{
			SoulID:   soulID,
			Target:   SoulPendingTargetShard,
			Category: in.Kind,
			Content:  in.Content,
			Findings: scrub.Findings,
			Source:   in.Source,
		})
		if err != nil {
			return RememberSoulResult{}, err
		}
		return RememberSoulResult{
			Status:   "held_pending",
			Pending:  &pending,
			Findings: scrub.Findings,
		}, nil
	case ScrubDowngradeEpisode:
		ep, err := m.Episodes()
		if err != nil {
			return RememberSoulResult{}, err
		}
		proj := strings.TrimSpace(in.ProjectKey)
		if proj == "" {
			proj = scrub.MatchedProject
		}
		episode, err := ep.AddEpisode(ctx, CompanionEpisodeInput{
			ProjectKey: proj,
			Summary:    in.Content,
			Tags:       append(append([]string(nil), in.Tags...), "downgraded-from-soul"),
			Source:     in.Source,
		})
		if err != nil {
			return RememberSoulResult{}, err
		}
		return RememberSoulResult{
			Status:   "downgraded_episode",
			Episode:  &episode,
			Findings: scrub.Findings,
		}, nil
	default:
		entry, err := m.soul.AppendShardEntry(in.SoulDir, in.SoulID, in.Kind, in.Content, in.Tags)
		if err != nil {
			return RememberSoulResult{}, err
		}
		return RememberSoulResult{
			Status: "saved",
			Entry:  &entry,
		}, nil
	}
}

// SaveUserDocResult reports whether a Settings drawer edit of persona.md or
// profile.md was saved directly or held in the approval queue by the scrubber.
type SaveUserDocResult struct {
	Status   string           `json:"status"` // "saved" | "held_pending"
	Pending  *SoulPendingItem `json:"pending,omitempty"`
	Findings []ScrubFinding   `json:"findings,omitempty"`
}

// SaveUserDoc scrubs a Settings drawer edit of persona.md or profile.md. Per
// ticket constraints, user edits through Settings are held in the approval
// queue on any scrubber hit rather than rejected outright.
func (m *CompanionMemory) SaveUserDoc(ctx context.Context, soulDir, rawSoulID string, target SoulPendingTarget, content string, activeProjects []string) (SaveUserDocResult, error) {
	if target != SoulPendingTargetPersona && target != SoulPendingTargetProfile {
		return SaveUserDocResult{}, fmt.Errorf("invalid soul document target %q", target)
	}
	if !utf8.ValidString(content) {
		return SaveUserDocResult{}, errors.New("soul document must be valid UTF-8")
	}
	if len(content) > companionSoulDocMaxBytes {
		return SaveUserDocResult{}, fmt.Errorf("soul document exceeds %d bytes", companionSoulDocMaxBytes)
	}
	soulID, err := ResolveSoulID(rawSoulID)
	if err != nil {
		return SaveUserDocResult{}, err
	}
	scrub := ScrubSoulContent(content, activeProjects)
	if scrub.Action != ScrubAllow {
		ep, err := m.Episodes()
		if err != nil {
			return SaveUserDocResult{}, err
		}
		pending, err := ep.AddPending(ctx, SoulPendingInput{
			SoulID:   soulID,
			Target:   target,
			Category: string(target),
			Content:  content,
			Findings: scrub.Findings,
			Source:   "settings",
		})
		if err != nil {
			return SaveUserDocResult{}, err
		}
		return SaveUserDocResult{
			Status:   "held_pending",
			Pending:  &pending,
			Findings: scrub.Findings,
		}, nil
	}
	if err := m.soul.WriteUserDoc(soulDir, soulID, target, content); err != nil {
		return SaveUserDocResult{}, err
	}
	return SaveUserDocResult{Status: "saved"}, nil
}

// ApprovePending approves a scrubber-held item (optionally with edited text),
// commits it to its target (persona.md, profile.md, or a JSONL shard), and
// removes it from soul_pending.
func (m *CompanionMemory) ApprovePending(ctx context.Context, soulDir string, id int64, editedContent *string) (SoulPendingItem, error) {
	ep, err := m.Episodes()
	if err != nil {
		return SoulPendingItem{}, err
	}
	item, found, err := ep.GetPending(ctx, id)
	if err != nil {
		return SoulPendingItem{}, err
	}
	if !found {
		return SoulPendingItem{}, os.ErrNotExist
	}
	content := item.Content
	if editedContent != nil {
		content = *editedContent
	}
	switch item.Target {
	case SoulPendingTargetPersona, SoulPendingTargetProfile:
		if err := m.soul.WriteUserDoc(soulDir, item.SoulID, item.Target, content); err != nil {
			return SoulPendingItem{}, err
		}
	case SoulPendingTargetShard:
		if _, err := m.soul.AppendShardEntry(soulDir, item.SoulID, item.Category, content, nil); err != nil {
			return SoulPendingItem{}, err
		}
	default:
		return SoulPendingItem{}, fmt.Errorf("unknown pending target %q", item.Target)
	}
	if _, err := ep.DeletePending(ctx, id); err != nil {
		return SoulPendingItem{}, err
	}
	item.Content = content
	return item, nil
}
