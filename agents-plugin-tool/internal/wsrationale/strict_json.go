package wsrationale

// FormatJSONWithin returns exactly FormatJSON(res), without a newline, if it
// fits in maxBytes. It never trims a group or clips a field.
func FormatJSONWithin(res Result, maxBytes int) (string, bool) {
	return FormatJSONWithinObserved(res, maxBytes, nil)
}

// FormatJSONWithinObserved reports how many records were probed and whether
// the full marshal is about to run. The observer belongs to this call only.
func FormatJSONWithinObserved(res Result, maxBytes int, observe func(records int, marshaling bool)) (string, bool) {
	p := jsonProbe{remaining: maxBytes, arrays: make(map[stringSlice]int)}
	fits := p.fits(res)
	if observe != nil {
		observe(p.records, fits)
	}
	if !fits {
		return "", false
	}
	return FormatJSON(res), true
}

// Like jsonMeasure, count the envelope with empty child arrays, then add
// children and commas. A single pass needs no prefix search or seq keys,
// which need not be unique in caller-built Results.
type jsonProbe struct {
	remaining int
	records   int
	arrays    map[stringSlice]int
}

func (p *jsonProbe) fits(res Result) bool {
	if p.remaining <= 0 {
		return false
	}
	v := newView(res)
	threads := res.Threads
	res.Threads = nil
	res.Omitted = p.sample(res.Omitted)
	p.remaining -= jsonSize(JSON(res))
	for ti, th := range threads {
		if ti > 0 {
			p.remaining--
		}
		if p.remaining <= 0 {
			return false
		}
		// A hand-built thread may need a union of every record's paths
		// for its header. Check the full records first in that case.
		deferHeader := v.full && th.Paths == nil
		if deferHeader && !p.recordsFit(v, th.Records) {
			return false
		}
		header, shown := v.jsonHeader(th)
		header.Paths = p.sample(header.Paths)
		p.remaining -= jsonSize(header)
		if !deferHeader && !p.recordsFit(v, shown) {
			return false
		}
	}
	return p.remaining >= 0
}

func (p *jsonProbe) recordsFit(v *view, records []Record) bool {
	for i, rec := range records {
		if i > 0 {
			p.remaining--
		}
		if p.remaining <= 0 {
			return false
		}
		p.records++
		jr := v.jsonRecord(rec)
		p.chargeString(jr.Text)
		jr.Text = ""
		if jr.Subject != nil {
			p.chargeString(*jr.Subject)
			jr.Subject = strPtr("")
		}
		if v.full {
			jr.Paths = presentArray(p.sample(rec.Paths))
			jr.Stems = presentArray(p.sample(rec.Stems))
		}
		jr.OtherStems = p.sample(rec.OtherStems)
		if p.remaining < 0 {
			return false
		}
		n := jsonSize(jr)
		if n == 0 { // invalid score in a caller-built record
			return false
		}
		p.remaining -= n
	}
	return p.remaining >= 0
}

// sample substitutes [""] for a nonempty string array, keeping omitempty
// behavior and the first pair of quotes in the envelope. Charge only the
// extra bytes. Bullets from one commit share immutable paths and stems.
func (p *jsonProbe) sample(items []string) []string {
	if len(items) == 0 || p.remaining < 0 {
		return nil
	}
	id := sliceID(items)
	if n, ok := p.arrays[id]; ok {
		p.remaining -= n
		return []string{""}
	}
	if len(items)-1 > p.remaining/3 { // even empty strings cannot fit
		p.remaining = -1
		return nil
	}
	start := p.remaining
	for i, s := range items {
		if i > 0 {
			p.remaining -= 3 // comma and quotes
		}
		p.chargeString(s)
		if p.remaining < 0 {
			return nil
		}
	}
	p.arrays[id] = start - p.remaining
	return []string{""}
}

// chargeString counts the escaped content between quotes. Probe large
// strings in rune-aligned chunks so escape expansion stays bounded.
func (p *jsonProbe) chargeString(s string) {
	if len(s) > p.remaining {
		p.remaining = -1
		return
	}
	const chunk = 4096
	if len(s) > chunk {
		start := 0
		for i := range s {
			if i-start >= chunk {
				p.remaining -= jsonSize(s[start:i]) - 2
				if p.remaining < 0 {
					return
				}
				start = i
			}
		}
		s = s[start:]
	}
	p.remaining -= jsonSize(s) - 2
}
