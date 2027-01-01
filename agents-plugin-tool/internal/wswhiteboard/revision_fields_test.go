package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// Explicit accounting is intentional: discovering fields automatically would
// let a new hashing input pass without adding an oracle exercise for its shape.
var revisionJSONShapes = map[string]string{
	"TopicView": "Name Label Anchor OrderSeq OrderMs Dependencies WaitingReady WaitingDropped Waiters Doc DocMarks BodyUpdatedAt DocStale Recap RecapAt RecapMs RecapClock RecapStamp LatestAgent LatestMessageEntry Head Stream Older PanelRecaps Timeline Asks Policy Acks Checks Expanded Collapsed Quiet State StateDiagnostic Closed RubberStamp UpdatedAt UpdatedStamp UpdatedMs UpdatedClock RelatedTopics Agents Tickets Live HasOpenTickets",
	"Entry":     "ID Kind PanelID PanelName LegacyContent ItemID Recap Text Role About ForPanel ForEntry At Imported TopicState TopicRelation AgentEvent BoardNotice WaitingOn UnblockedReceipt Inputs InputsFloor Seq AnswerSentAt Mockup",
	// EntryView's promoted Entry.MarshalJSON hides all its display extras.
	"EntryView":             "Entry",
	"EntryRun":              "Entry Systems",
	"EntryPage":             "Runs Count",
	"ItemView":              "ID Label Class Status Held Title Options RecLetter RecText Rationale Answer AnswerLetter AnswerText AnswerQuote AnsweredAt CommentReasked AnswerClock ReaskClock Links",
	"OptionView":            "Letter Text Recommended Picked",
	"clockView":             "At Ms Stamp Clock Class",
	"DependencyView":        "Token Label Topic Anchor Status Resolved Derived",
	"BlockMark":             "Block Kind",
	"MockupMeta":            "Root SHA256",
	"TopicState":            "Value Entry Run Owner ETAMinutes",
	"TopicRun":              "ID StartedAt Owner InitialETAMinutes ETAMinutes ExtensionCount DeadlineAt",
	"StateDiagnostic":       "Entry Code",
	"TopicRelation":         "Topic Role Remove",
	"AgentBadge":            "ReplyID Role Status Label Model Tier Holding Alive",
	"TicketBadge":           "Stem Name Status",
	"timelinePart":          "RangeTime Rows Gap Above Count From To After Before",
	"timelineRow":           "Key From To Reasked AnswerTarget Page Item Created Members Ask Answer LatestAnswer Stub Clock At Ms Stamp Inputs",
	"rangeTimeView":         "FromMs ToMs Stamp",
	"inputHeader":           "InboxID SentAt Excerpt ChipIDs",
	"inputChip":             "ID Answer",
	"askGroup":              "Kind Asks",
	"openAsk":               "Item Entry Clock Reasked At Stamp PreviousID PreviousQuote PreviousClock Ms",
	"TopicProjection":       "Name Label State Owner Eta WaitingOn UpdatedAt Closed HeadlineRef Counts Relations Th After Root Nodes EntriesOrder Entries ItemsOrder Items SettledItems Pairings LazyHistory Mermaid Math",
	"TopicEtaState":         "Minutes StartedAt DueAt",
	"TopicCounts":           "Open Answered Held Ack",
	"TopicRelations":        "Agents Tickets Topics Deps",
	"KeyedChip":             "Key Label Status Anchor",
	"NodeProjection":        "Kind Ref Match Children Slots",
	"EntryProjection":       "Node Kind Parent Fold Panel Item Historical Current",
	"ItemProjection":        "Node Class Status Held Entry",
	"HistoryItemProjection": "ID Node Status Class",
	"ReplyPairFact":         "Reply Panel PanelEntry Anchor",
	"LazyHistoryMeta":       "Gaps Hidden More",
	"BoardShellState":       "Ref Mermaid Math CountPolicy CountAcks LazyHistory",
	"RenderedFragment":      "Hash Kind HTML Frame",
	"FramedDocSpec":         "Key Topic Entry Sandbox Relay",
	"VersionRef":            "ID Clock At Stamp Ms Version",
	"panelDiff":             "Added Modified Removed",
	"entryDependency":       "Base Clock Stamp Ms Open Historical Current Version Of Newest Prior BoundName ReplyPanel ReplyEntry DiffOld Diff Paired Item",
	"timelineDependency":    "Row Entries Created Members Inputs",
	"inputDependency":       "Header Clock Stamp Chips",
	"relationDependency":    "TopicRelation Label",
	"stateBadgeView":        "Class Icon Label Owner Description ETA Elapsed Estimate Initial Extensions Percent OverMinutes Over",
}

// Keep the anonymous context wrapper independent of projectionContext's hash.
func revisionContextValue(p *pageData) any {
	return struct {
		Lang, Reply                                           string
		Layout                                                Layout
		Lazy, File, Image, DocImage, Actions, Outside, Mockup bool
		Items, Stored                                         map[int]bool
		Panels, StoredPanels                                  map[string]bool
	}{p.Lang, p.ReplyID, p.Layout, p.LazyHistory, p.FileText != nil, p.ImageSrc != nil, p.DocImageSrc != nil, p.FileActions != nil, p.OutsideImage != nil, p.MockupSrc != nil, p.onPage, p.Stored, p.panelOnPage, p.StoredPanels}
}

func revisionItemSource(list, field string) func(*TopicView) {
	return func(topic *TopicView) {
		item := reflect.New(reflect.TypeOf(ItemView{})).Elem()
		target := item.FieldByName(field)
		switch field {
		case "Options":
			target.Set(reflect.ValueOf([]OptionView{{Text: "<ws:wref topic=\"plan\"/>"}}))
		case "Links":
			target.Set(reflect.ValueOf([]string{"<ws:wref topic=\"plan\"/>"}))
		default:
			target.SetString("<ws:wref topic=\"plan\"/>")
		}
		reflect.ValueOf(topic).Elem().FieldByName(list).Set(reflect.ValueOf([]ItemView{item.Interface().(ItemView)}))
	}
}

// revisionSample provides one small, valid value per shape. Recursive shapes
// terminate at their next occurrence, rather than constructing huge fixtures.
func revisionSample(typ reflect.Type, active map[reflect.Type]bool) reflect.Value {
	v := reflect.New(typ).Elem()
	if typ == reflect.TypeOf(json.RawMessage{}) {
		v.SetBytes([]byte(" {\"z\":2,\"a\":\"<>&\"} "))
		return v
	}
	switch typ.Kind() {
	case reflect.String:
		v.SetString("fixture<>&\"\\\n\u2028\u2029\xff")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(7)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(7)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1.25)
	case reflect.Interface:
		v.Set(reflect.ValueOf(map[string]any{"z": "<>&\xff", "a": []any{nil, true}}))
	case reflect.Pointer:
		if !active[typ.Elem()] {
			v.Set(reflect.New(typ.Elem()))
			v.Elem().Set(revisionSample(typ.Elem(), active))
		}
	case reflect.Slice:
		if !active[typ.Elem()] {
			v.Set(reflect.MakeSlice(typ, 1, 1))
			v.Index(0).Set(revisionSample(typ.Elem(), active))
		}
	case reflect.Map:
		v.Set(reflect.MakeMap(typ))
		if !active[typ.Elem()] {
			v.SetMapIndex(revisionSample(typ.Key(), active), revisionSample(typ.Elem(), active))
		}
	case reflect.Struct:
		if active[typ] {
			return v
		}
		active[typ] = true
		defer delete(active, typ)
		for i := 0; i < typ.NumField(); i++ {
			if typ.Field(i).IsExported() {
				v.Field(i).Set(revisionSample(typ.Field(i).Type, active))
			}
		}
	default:
		panic("unaccounted revision sample type: " + typ.String())
	}
	return v
}

func revisionShapeFields(t *testing.T, typ reflect.Type, anonymous string) []int {
	t.Helper()
	name := typ.Name()
	expected, known := revisionJSONShapes[name]
	if name == "entryBase" || name == "entryJSON" {
		expected, known = revisionJSONShapes["Entry"]
	}
	if name == "" {
		expected, known = anonymous, anonymous != ""
	}
	if !known {
		t.Fatalf("unaccounted JSON shape %s", typ)
	}
	var fields []int
	var names []string
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		embedded := f.Type
		if embedded.Kind() == reflect.Pointer {
			embedded = embedded.Elem()
		}
		// encoding/json can expose exported children of an unexported
		// anonymous struct too; such an addition must not escape accounting.
		visible := f.IsExported() || (f.Anonymous && embedded.Kind() == reflect.Struct)
		if !visible || strings.Split(f.Tag.Get("json"), ",")[0] == "-" {
			continue
		}
		// The sole custom-marshaler boundary in this graph promotes Entry's
		// method; sibling display fields are checked separately below.
		if typ == reflect.TypeOf(EntryView{}) && f.Name != "Entry" {
			continue
		}
		fields = append(fields, i)
		names = append(names, f.Name)
	}
	if got := strings.Join(names, " "); got != expected {
		t.Fatalf("%s JSON fields = %q, accounted = %q; add a legacy-oracle exercise for the new shape", typ, got, expected)
	}
	return fields
}

// Each mutation travels back through the enclosing pointer/slice/map/struct,
// so a nested-field exercise tests the actual root hash, not only a leaf hash.
func revisionFieldVariants(t *testing.T, typ reflect.Type, anonymous, path string, active map[reflect.Type]bool, emit func(string, reflect.Value)) {
	t.Helper()
	if typ == reflect.TypeOf(json.RawMessage{}) {
		return
	}
	switch typ.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map:
		elem := typ.Elem()
		revisionFieldVariants(t, elem, "", path+"/element", active, func(name string, child reflect.Value) {
			v := reflect.New(typ).Elem()
			switch typ.Kind() {
			case reflect.Pointer:
				v.Set(reflect.New(elem))
				v.Elem().Set(child)
			case reflect.Slice:
				v.Set(reflect.MakeSlice(typ, 1, 1))
				v.Index(0).Set(child)
			case reflect.Map:
				v.Set(reflect.MakeMap(typ))
				v.SetMapIndex(revisionSample(typ.Key(), map[reflect.Type]bool{}), child)
			}
			emit(name, v)
		})
	case reflect.Struct:
		fields := revisionShapeFields(t, typ, anonymous)
		if active[typ] {
			return
		}
		active[typ] = true
		defer delete(active, typ)
		for _, i := range fields {
			f := typ.Field(i)
			fieldPath := path + "/" + f.Name
			wrap := func(name string, child reflect.Value) {
				v := reflect.New(typ).Elem()
				v.Field(i).Set(child)
				emit(name, v)
			}
			wrap(fieldPath, revisionSample(f.Type, map[reflect.Type]bool{}))
			if f.Type.Kind() == reflect.Slice {
				wrap(fieldPath+"/empty", reflect.MakeSlice(f.Type, 0, 0))
			}
			if f.Type.Kind() == reflect.Map {
				wrap(fieldPath+"/empty", reflect.MakeMap(f.Type))
			}
			revisionFieldVariants(t, f.Type, "", fieldPath, active, wrap)
		}
	}
}

func TestRevisionJSONFieldCoverage(t *testing.T) {
	p := revisionPage()
	roots := []struct {
		name      string
		value     any
		anonymous string
	}{
		{"topic", TopicView{}, ""},
		{"projection", TopicProjection{}, ""},
		{"fragment", RenderedFragment{}, ""},
		{"shell", BoardShellState{}, ""},
		{"context", revisionContextValue(&p), "Lang Reply Layout Lazy File Image DocImage Actions Outside Mockup Items Stored Panels StoredPanels"},
		{"dependency", struct {
			Context, Kind string
			Data          any
			References    []string
		}{}, "Context Kind Data References"},
	}
	anonymous := map[string]string{
		"topic":   "Name Anchor LatestMessageEntry OrderSeq OrderMs Quiet Closed Asks Acks Tickets Ready State Diagnostic",
		"history": "Name Total Versions Panels Lines",
		"treply":  "Name Label",
		"doc":     "Name At Class Doc Recap Fold RecapFold Summary Head RecapAt RecapStamp RecapClock RecapMs",
		"head":    "Topic Relations Ask Open Held Ack HasAcks Headline Badge",
		"row":     "Key From To Count",
		"fold":    "First Range Preview RangeTime Count Logs Sys",
		"entry":   "Entry PriorSource Slots",
		"item":    "Item Static History AskClock AskAt AskReasked AskStamp AskEntry PreviousID PreviousQuote PreviousClock RationaleSurface AskMs",
		"gap":     "Part Rows Slots",
	}
	for _, lazy := range []bool{false, true} {
		p.LazyHistory = lazy
		for _, input := range revisionNodeInputs(&p) {
			data, _ := p.nodeDependencies(input.name, input.data)
			roots = append(roots, struct {
				name      string
				value     any
				anonymous string
			}{
				fmt.Sprintf("node-%s-lazy-%t", input.name, lazy), data, anonymous[input.name],
			})
		}
	}
	for _, root := range roots {
		t.Run(root.name, func(t *testing.T) {
			exercise := func(name string, v reflect.Value) {
				t.Run(name, func(t *testing.T) {
					checkProjectionHash(t, v.Interface())
					if topic, ok := v.Interface().(TopicView); ok {
						checkTopicRevision(t, topic, revisionPage())
					}
					// Exercise the same shape below an interface, as dependencyKey
					// does; reflection alone cannot enumerate interface contents.
					wrapped := struct {
						Context, Kind string
						Data          any
						References    []string
					}{
						"context", "fixture", v.Interface(), []string{"z", "a"},
					}
					checkProjectionHash(t, wrapped)
				})
			}
			typ := reflect.TypeOf(root.value)
			exercise("zero", reflect.Zero(typ))
			exercise("populated", revisionSample(typ, map[reflect.Type]bool{}))
			revisionFieldVariants(t, typ, root.anonymous, "fields", map[reflect.Type]bool{}, exercise)
		})
	}
	t.Run("promoted-display-boundary", func(t *testing.T) {
		typ := reflect.TypeOf(EntryView{})
		var names []string
		for i := 1; i < typ.NumField(); i++ {
			names = append(names, typ.Field(i).Name)
		}
		expected := "Clock Stamp Ms Open Historical Current Version Of Newest Prior BoundName Diff PairedReply ReplyPanel ReplyEntry Item"
		if strings.Join(names, " ") != expected {
			t.Fatalf("unaccounted EntryView display fields: %v", names)
		}
		base := EntryView{Entry: Entry{ID: "e1", Kind: EntryAgent}}
		before := checkTopicRevision(t, TopicView{Stream: EntryPage{Runs: []EntryRun{{Entry: base}}}}, revisionPage())
		for i := 1; i < typ.NumField(); i++ {
			t.Run(typ.Field(i).Name, func(t *testing.T) {
				v := reflect.ValueOf(&base).Elem()
				old := reflect.New(typ.Field(i).Type).Elem()
				old.Set(v.Field(i))
				defer v.Field(i).Set(old)
				v.Field(i).Set(revisionSample(typ.Field(i).Type, map[reflect.Type]bool{}))
				raw, err := json.Marshal(base)
				if err != nil {
					t.Fatal(err)
				}
				entryRaw, err := json.Marshal(base.Entry)
				if err != nil {
					t.Fatal(err)
				}
				if string(raw) != string(entryRaw) {
					t.Fatalf("display field entered promoted JSON: %s", raw)
				}
				if got := checkTopicRevision(t, TopicView{Stream: EntryPage{Runs: []EntryRun{{Entry: base}}}}, revisionPage()); got != before {
					t.Fatal("non-reference display field entered topic revision")
				}
			})
		}
	})
}
