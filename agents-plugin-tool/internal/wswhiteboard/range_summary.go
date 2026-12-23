package wswhiteboard

import (
	"database/sql"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// Range facts are Type 4 disposable derived rows, keyed separately from live
// topic payloads. Cold live opens select ONLY board/topic keys and never decode
// these rows. No schema/authoritative-table change: old writers ignore this
// table and invalidate its generation stamp. Format/generation mismatch causes
// exactly one rebuild. Each range reads only its selected entry IDs.
const rangeFactPrefix = "$range:"

type rangeEntryFact struct {
	Reply   *replyPairFact    `json:"r,omitempty"`
	Embed   string            `json:"b,omitempty"`
	Seq     int               `json:"-"`
	Version *panelVersionFact `json:"v,omitempty"`
	First   bool              `json:"f,omitempty"`
	Changed bool              `json:"c,omitempty"`
	Created []int             `json:"a,omitempty"`
	Inputs  []inputHeader     `json:"i,omitempty"`
}

func buildRangeFacts(f topicFacts, entries []Entry) map[string]rangeEntryFact {
	out := map[string]rangeEntryFact{}
	for _, e := range entries {
		fact := rangeEntryFact{Seq: e.Seq, Created: slices.Clone(f.Timeline.CreatedAt[e.ID])}
		fact.Embed = f.Stream.Embeds[e.ID]
		if reply, ok := f.Stream.Replies[e.ID]; ok {
			fact.Reply = &reply
		}
		if version, ok := f.Stream.Versions[e.ID]; ok {
			fact.Version = &version
		}
		if f.Timeline.FirstBatch[e.Seq] == e.ID {
			fact.First = true
			fact.Changed = f.Timeline.Changed[e.Seq]
			fact.Inputs = cloneInputHeaders(f.Inputs[e.Seq])
		}
		if fact.Version != nil || fact.Reply != nil || fact.Embed != "" || fact.First || len(fact.Created) > 0 {
			out[e.ID] = fact
		}
	}
	return out
}

// cloneRangeEntryFact deep-copies one range fact's slices and pointers.
func cloneRangeEntryFact(fact rangeEntryFact) rangeEntryFact {
	fact.Created = slices.Clone(fact.Created)
	fact.Inputs = cloneInputHeaders(fact.Inputs)
	if fact.Reply != nil {
		reply := *fact.Reply
		fact.Reply = &reply
	}
	if fact.Version != nil {
		version := *fact.Version
		fact.Version = &version
	}
	return fact
}

// Only the batch's first entry can show its input header. Copy on change;
// previously published summaries remain immutable across failed transactions.
func refreshRangeInputs(facts map[string]rangeEntryFact, inputs map[int][]inputHeader) map[string]rangeEntryFact {
	return refreshRangeInputsLookup(facts, func(seq int) ([]inputHeader, bool) {
		v, ok := inputs[seq]
		return v, ok
	})
}

func refreshRangeInputsLookup(facts map[string]rangeEntryFact, lookup func(int) ([]inputHeader, bool)) map[string]rangeEntryFact {
	var out map[string]rangeEntryFact
	for id, fact := range facts {
		if !fact.First {
			continue
		}
		next, _ := lookup(fact.Seq)
		if reflect.DeepEqual(fact.Inputs, next) {
			continue
		}
		if out == nil {
			out = make(map[string]rangeEntryFact, len(facts))
			for key, v := range facts {
				out[key] = cloneRangeEntryFact(v)
			}
		}
		fact = cloneRangeEntryFact(fact)
		fact.Inputs = cloneInputHeaders(next)
		out[id] = fact
	}
	if out == nil {
		return facts
	}
	return out
}

func writeRangeFacts(tx *sql.Tx, next, prior map[string]rangeEntryFact) error {
	for id := range prior {
		if _, ok := next[id]; !ok {
			if _, err := tx.Exec("DELETE FROM display_summary WHERE topic_dir=?", rangeFactPrefix+id); err != nil {
				return err
			}
		}
	}
	for id, fact := range next {
		if old, ok := prior[id]; ok && reflect.DeepEqual(old, fact) {
			continue
		}
		raw, err := json.Marshal(fact)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO display_summary(topic_dir,payload) VALUES(?,?) ON CONFLICT(topic_dir) DO UPDATE SET payload=excluded.payload", rangeFactPrefix+id, raw); err != nil {
			return err
		}
	}
	return nil
}

func (b *BoardDB) rangeFactsLocked(summary *topicDisplaySummary, entries []Entry) (topicFacts, error) {
	// The returned facts are handed to view builders that may retain
	// them; deep-copy the cached summary graphs they retain so they never
	// alias it. The per-entry range fields are rebuilt from the selected
	// range rows below, so they start empty instead of being cloned from
	// the summary only to be discarded.
	src := summary.Facts
	f := topicFacts{
		Stream: streamFacts{
			Panels:        maps.Clone(src.Stream.Panels),
			Transitions:   maps.Clone(src.Stream.Transitions),
			LatestAgent:   cloneEntryPtr(src.Stream.LatestAgent),
			Total:         src.Stream.Total,
			Lines:         src.Stream.Lines,
			PanelVersions: src.Stream.PanelVersions,
			LatestLogs:    slices.Clone(src.Stream.LatestLogs),
			Versions:      map[string]panelVersionFact{},
		},
		Timeline: timelineFacts{
			Anchors:    maps.Clone(src.Timeline.Anchors),
			Spans:      slices.Clone(src.Timeline.Spans),
			FirstAsk:   maps.Clone(src.Timeline.FirstAsk),
			LastAnswer: maps.Clone(src.Timeline.LastAnswer),
			Comments:   maps.Clone(src.Timeline.Comments),
			CreatedAt:  map[string][]int{},
			FirstBatch: map[int]string{},
			Changed:    map[int]bool{},
		},
		State:         cloneTopicStateView(src.State),
		Waiting:       cloneWaitingDeclaration(src.Waiting),
		Agents:        maps.Clone(src.Agents),
		Relations:     slices.Clone(src.Relations),
		Head:          cloneEntryPtr(src.Head),
		UpdatedAt:     src.UpdatedAt,
		LegacyContent: src.LegacyContent,
		Inputs:        map[int][]inputHeader{},
		ImagePaths:    slices.Clone(src.ImagePaths),
	}
	facts := summary.Range
	if facts == nil {
		keys := make([]any, 0, len(entries))
		for _, e := range entries {
			keys = append(keys, rangeFactPrefix+e.ID)
		}
		marks := strings.TrimSuffix(strings.Repeat("?,", len(keys)), ",")
		b.observe("range-facts-read")
		rows, err := b.db.Query("SELECT topic_dir,payload FROM display_summary WHERE topic_dir IN ("+marks+")", keys...)
		if err != nil {
			return f, err
		}
		defer rows.Close()
		facts = map[string]rangeEntryFact{}
		decoded := 0
		defer func() { b.observeRows("range-facts-read", decoded) }()
		for rows.Next() {
			var key string
			var raw []byte
			if err := rows.Scan(&key, &raw); err != nil {
				return f, err
			}
			var fact rangeEntryFact
			if err := json.Unmarshal(raw, &fact); err != nil {
				return f, err
			}
			facts[strings.TrimPrefix(key, rangeFactPrefix)] = fact
			decoded++
		}
		if err := rows.Err(); err != nil {
			return f, err
		}
	}
	for _, e := range entries {
		fact := facts[e.ID]
		if fact.Reply != nil {
			if f.Stream.Replies == nil {
				f.Stream.Replies = map[string]replyPairFact{}
			}
			f.Stream.Replies[e.ID] = *fact.Reply
		}
		if fact.Embed != "" {
			if f.Stream.Embeds == nil {
				f.Stream.Embeds = map[string]string{}
			}
			f.Stream.Embeds[e.ID] = fact.Embed
		}
		if fact.Version != nil {
			f.Stream.Versions[e.ID] = *fact.Version
		}
		if len(fact.Created) > 0 {
			f.Timeline.CreatedAt[e.ID] = slices.Clone(fact.Created)
		}
		if fact.First {
			f.Timeline.FirstBatch[e.Seq] = e.ID
			f.Timeline.Changed[e.Seq] = fact.Changed
			f.Inputs[e.Seq] = cloneInputHeaders(fact.Inputs)
		}
	}
	return f, nil
}

// Like summary.Entries, Range is a private lazy cache guarded by b.mu and
// absent from published projections. Warming it must preserve summary pointer
// identity: incremental writes reuse untouched topic summaries.
func (b *BoardDB) warmRangeFactsLocked() {
	if b.display == nil {
		return
	}
	facts := b.collectTopicFactsLocked(b.state)
	for _, doc := range b.state.Topics {
		if summary := b.display.Topics[doc.Name]; summary != nil {
			if summary.Range == nil {
				summary.Range = buildRangeFacts(facts[doc.Name], doc.Entries)
			}
			if summary.TailRows == nil {
				summary.TailRows = timelineShells(doc.Entries)
			}
		}
	}
}
