package wsdashboard

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

var defaultSessionFirstNames = []string{
	"Ada",
	"Alex",
	"Alma",
	"Aria",
	"Arlo",
	"Astrid",
	"Bea",
	"Ben",
	"Bram",
	"Cal",
	"Cara",
	"Chloe",
	"Clara",
	"Clark",
	"Cole",
	"Cora",
	"Dana",
	"Darcy",
	"Dean",
	"Delia",
	"Drew",
	"Eli",
	"Ella",
	"Emil",
	"Emma",
	"Enzo",
	"Evan",
	"Faye",
	"Felix",
	"Fern",
	"Finn",
	"Flora",
	"Gabe",
	"Gemma",
	"Grace",
	"Gwen",
	"Hana",
	"Hazel",
	"Ian",
	"Ida",
	"Iris",
	"Jack",
	"Jade",
	"Joel",
	"Josie",
	"Jude",
	"June",
	"Kai",
	"Kara",
	"Kate",
	"Lana",
	"Leah",
	"Leo",
	"Liam",
	"Luca",
	"Mae",
	"Marco",
	"Max",
	"Maya",
	"Miles",
	"Milo",
	"Mina",
	"Nadia",
	"Nate",
	"Nell",
	"Nico",
	"Nora",
	"Olive",
	"Otis",
	"Otto",
	"Owen",
	"Paige",
	"Paul",
	"Penny",
	"Pippa",
	"Quinn",
	"Rae",
	"Reid",
	"Remi",
	"Robin",
	"Rory",
	"Ruby",
	"Sadie",
	"Sage",
	"Sam",
	"Sara",
	"Seth",
	"Tara",
	"Tess",
	"Theo",
	"Toby",
	"Uma",
	"Vera",
	"Violet",
	"Wren",
	"Xander",
	"Yara",
	"Zane",
	"Zara",
	"Zoe",
}

var defaultSessionLastNames = []string{
	"Ainsworth",
	"Aldridge",
	"Alston",
	"Appleby",
	"Ashworth",
	"Bakerfield",
	"Barnaby",
	"Beckwith",
	"Beechwood",
	"Bellwether",
	"Bramble",
	"Burgerman",
	"Butterfield",
	"Calloway",
	"Candlewick",
	"Cheeseman",
	"Chestnut",
	"Cloverly",
	"Cobbleton",
	"Cogswell",
	"Copperton",
	"Davenport",
	"Denholm",
	"Dovecote",
	"Eastbrook",
	"Edgerton",
	"Eldridge",
	"Ellsworth",
	"Everly",
	"Fairweather",
	"Feldspar",
	"Fenwick",
	"Fletcher",
	"Frobisher",
	"Galloway",
	"Goldfinch",
	"Goodfellow",
	"Halliday",
	"Halstead",
	"Hargrove",
	"Hartwell",
	"Hedgerow",
	"Holbrook",
	"Honeycomb",
	"Idlewild",
	"Inglewood",
	"Ingram",
	"Jamison",
	"Juniper",
	"Kensington",
	"Kenworthy",
	"Kettlewell",
	"Kirkwood",
	"Larkspur",
	"Lightfoot",
	"Lindholm",
	"Littleton",
	"Lockwood",
	"Mapleton",
	"Marigold",
	"Meadowbrook",
	"Merriweather",
	"Mossman",
	"Nettleton",
	"Newberry",
	"Norbury",
	"Northbrook",
	"Oakhurst",
	"Oatley",
	"Overton",
	"Paddock",
	"Parkhurst",
	"Pebbleton",
	"Pennycook",
	"Plumtree",
	"Ransome",
	"Redwood",
	"Renfrew",
	"Ridgeway",
	"Rothwell",
	"Seabrook",
	"Sedgwick",
	"Silverton",
	"Steadman",
	"Summerfield",
	"Sweetman",
	"Thistleton",
	"Thorndike",
	"Treadwell",
	"Unwin",
	"Vaughan",
	"Vickery",
	"Wainwright",
	"Wakefield",
	"Waterhouse",
	"Wetherby",
	"Willoughby",
	"Winthrop",
	"Yarborough",
	"Youngman",
}

func labelKey(label string) string {
	return strings.ToLower(strings.TrimSpace(label))
}

func normalizedLabelSet(activeLabels map[string]struct{}) map[string]struct{} {
	used := make(map[string]struct{}, len(activeLabels))
	for label := range activeLabels {
		if key := labelKey(label); key != "" {
			used[key] = struct{}{}
		}
	}
	return used
}

func truncateLabelRunes(label string, max int) string {
	if max <= 0 {
		return ""
	}
	if utf8.RuneCountInString(label) <= max {
		return label
	}
	return string([]rune(label)[:max])
}

// uniqueSessionLabelUsed dedupes label against a normalized active-label set.
// Collisions receive a space + 2-based integer suffix bounded to maxLabelRunes.
func uniqueSessionLabelUsed(label string, used map[string]struct{}) string {
	base := strings.TrimSpace(truncateLabelRunes(strings.TrimSpace(label), maxLabelRunes))
	if base == "" {
		return generateDefaultSessionNameUsed(used)
	}
	if _, exists := used[labelKey(base)]; !exists {
		return base
	}
	for n := 2; ; n++ {
		suffix := " " + strconv.Itoa(n)
		limit := maxLabelRunes - utf8.RuneCountInString(suffix)
		prefix := ""
		if limit > 0 {
			prefix = strings.TrimRight(truncateLabelRunes(base, limit), " ")
		}
		candidate := prefix + suffix
		if _, exists := used[labelKey(candidate)]; !exists {
			return candidate
		}
	}
}

// UniqueSessionLabel returns a case-insensitive unique label for an active
// reservation. An empty label generates a default session name, a unique
// explicit label is preserved, and collisions get " 2", " 3", ... within
// maxLabelRunes.
func UniqueSessionLabel(label string, active map[string]struct{}) string {
	return uniqueSessionLabelUsed(label, normalizedLabelSet(active))
}

func generateDefaultSessionName(activeLabels map[string]struct{}) string {
	return generateDefaultSessionNameUsed(normalizedLabelSet(activeLabels))
}

func generateDefaultSessionNameUsed(used map[string]struct{}) string {
	pair := func(i int) string { return defaultSessionFirstNames[i/100] + " " + defaultSessionLastNames[i%100] }
	for attempt := 0; attempt < 64; attempt++ {
		n, err := rand.Int(rand.Reader, big.NewInt(10000))
		if err != nil {
			break
		}
		name := pair(int(n.Int64()))
		if _, exists := used[labelKey(name)]; !exists {
			return name
		}
	}
	for i := 0; i < 10000; i++ {
		name := pair(i)
		if _, exists := used[labelKey(name)]; !exists {
			return name
		}
	}
	return uniqueSessionLabelUsed(pair(0), used)
}

// InitializeLeadLabel reserves and persists a label before a lead is published.
// active contains only resident open conversations; historical labels are never scanned.
func (d *Daemon) InitializeLeadLabel(id, label string, active map[string]struct{}) (string, error) {
	d.labelMu.Lock()
	defer d.labelMu.Unlock()
	used := make(map[string]struct{}, len(active))
	add := func(replyID, value string) {
		if replyID == "" || replyID == id {
			return
		}
		if key := labelKey(value); key != "" {
			used[key] = struct{}{}
		}
	}
	for replyID := range active {
		if replyID == id {
			continue
		}
		if cached, ok := d.labels[replyID]; ok {
			add(replyID, cached)
		}
	}
	if d.index != nil {
		for _, session := range d.index.Sessions() {
			if session.ReplyID == id || !session.Live || session.EndedAt != "" {
				continue
			}
			// Skip transient stale index rows for sessions the runner already closed.
			if d.closedAt(session.ReplyID) != "" {
				continue
			}
			if cached, ok := d.labels[session.ReplyID]; ok {
				add(session.ReplyID, cached)
			} else {
				add(session.ReplyID, session.Label)
			}
		}
	}
	label = uniqueSessionLabelUsed(label, used)
	if d.meta != nil {
		if err := d.meta.SetLabel(context.Background(), id, label); err != nil {
			return "", err
		}
	} else if err := writeSessionLabel(SessionDir(d.dir, id), label); err != nil {
		return "", err
	}
	if d.labels == nil {
		d.labels = map[string]string{}
	}
	d.labels[id] = label
	return label, nil
}

// NewSessionLabel validates explicit labels identically to inline rename.
func NewSessionLabel(raw string) (string, error) {
	if strings.ContainsRune(raw, '"') {
		return "", fmt.Errorf("a session label cannot contain double quotes")
	}
	return cleanLabel(raw)
}

// DefaultSessionName is the standalone runner's memory-only naming fallback.
func DefaultSessionName(active map[string]struct{}) string { return generateDefaultSessionName(active) }

// WriteSessionLabel stores a validated label in legacy file-backed sessions.
func WriteSessionLabel(dir, label string) error { return writeSessionLabel(dir, label) }
