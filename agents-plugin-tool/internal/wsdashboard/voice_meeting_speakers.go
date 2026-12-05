package wsdashboard

import (
	"encoding/binary"
	"fmt"
	"math"
	"sort"
)

func overlapSeconds(a, b, c, d float64) float64 { return math.Max(0, math.Min(b, d)-math.Max(a, c)) }

func (m *voiceMeeting) canonicalize(segs []meetingSegment, up voiceUpload, diarized bool) []meetingSegment {
	overlap := up.overlapMS / 1000
	chunkStart := up.chunkStartMS / 1000
	// meeting.ts prefixes the previous sealed chunk's tail, while its capture
	// clock advances across VAD-discarded silence. Provider t < overlap maps
	// to prevEnd-overlap+t; t >= overlap maps to chunkStart+(t-overlap).
	// Bound an inconsistent previous end to [0, chunkStart], and never match
	// a prefix before meeting time zero or without a previous chunk.
	prefixEnd := math.Max(0, math.Min(m.previousChunkEndMS/1000, chunkStart))
	prefixOffset := prefixEnd - overlap
	labels := make(map[string]string)
	used := make(map[string]bool)
	// A reference name is already a canonical identity, even outside overlap.
	if m.diarizer.references() {
		for _, s := range segs {
			for _, ref := range m.references {
				if s.Speaker == ref.name {
					labels[s.Speaker] = ref.name
					used[ref.name] = true
				}
			}
		}
	}
	type pair struct {
		provider, canonical string
		seconds             float64
	}
	var pairs []pair
	order := make([]string, 0)
	scores := make(map[string]map[string]float64)
	for _, s := range segs {
		if scores[s.Speaker] == nil {
			scores[s.Speaker] = make(map[string]float64)
			order = append(order, s.Speaker)
		}
		for _, old := range m.tail {
			scores[s.Speaker][old.Speaker] += overlapSeconds(math.Max(0, s.Start+prefixOffset), math.Min(s.End, overlap)+prefixOffset, old.Start, old.End)
		}
	}
	for _, label := range order {
		// Tail order gives deterministic ties without relying on map iteration.
		seen := make(map[string]bool)
		for _, old := range m.tail {
			if score := scores[label][old.Speaker]; !seen[old.Speaker] && score >= .5 {
				pairs = append(pairs, pair{label, old.Speaker, score})
			}
			seen[old.Speaker] = true
		}
	}
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].seconds > pairs[j].seconds })
	for _, p := range pairs {
		if labels[p.provider] == "" && !used[p.canonical] {
			labels[p.provider] = p.canonical
			used[p.canonical] = true
		}
	}
	out := make([]meetingSegment, 0, len(segs))
	for _, s := range segs {
		if s.End <= overlap {
			continue
		}
		if s.Start < overlap {
			if len(s.words) > 0 {
				var text string
				start, end := s.End, s.Start
				for _, word := range s.words {
					if word.End <= overlap {
						continue
					}
					if text != "" {
						text += " "
					}
					text += word.Text
					start = math.Min(start, math.Max(overlap, word.Start))
					end = math.Max(end, word.End)
				}
				if text == "" {
					continue
				}
				s.Start, s.End, s.Text = start, end, text
			} else if s.End-overlap <= overlap-s.Start {
				continue
			}
		}
		if !diarized {
			s.Speaker = "speaker_1"
			if m.speakers == 0 {
				m.speakers = 1
			}
		} else {
			canonical := labels[s.Speaker]
			if canonical == "" {
				m.speakers++
				canonical = fmt.Sprintf("speaker_%d", m.speakers)
				labels[s.Speaker] = canonical
			}
			s.Speaker = canonical
		}
		// A retained whole-text straddler still starts at the new-audio boundary;
		// a VAD gap is not part of this upload's new speech.
		s.Start = chunkStart + math.Max(0, s.Start-overlap)
		s.End = chunkStart + math.Max(0, s.End-overlap)
		s.words = nil
		out = append(out, s)
	}
	// Keep only text/labels/times from the final overlap window; no upload audio.
	m.tail = nil
	for _, s := range out {
		if s.End > up.chunkEndMS/1000-4 {
			m.tail = append(m.tail, s)
		}
	}
	m.previousChunkEndMS = up.chunkEndMS
	return out
}

// pcm16WAV accepts RIFF chunks (including padding), rather than assuming the
// client's current 44-byte header. The returned slices still refer to the upload.
func pcm16WAV(raw []byte) (format, pcm []byte, rate, align int) {
	if len(raw) < 12 || string(raw[:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return
	}
	for pos := 12; pos+8 <= len(raw); {
		size64 := uint64(binary.LittleEndian.Uint32(raw[pos+4 : pos+8]))
		start := pos + 8
		if size64 > uint64(len(raw)-start) {
			return nil, nil, 0, 0
		}
		size := int(size64)
		switch string(raw[pos : pos+4]) {
		case "fmt ":
			format = raw[start : start+size]
		case "data":
			pcm = raw[start : start+size]
		}
		pos = start + size + (size % 2)
	}
	if len(format) < 16 || binary.LittleEndian.Uint16(format) != 1 || binary.LittleEndian.Uint16(format[14:]) != 16 {
		return nil, nil, 0, 0
	}
	rate = int(binary.LittleEndian.Uint32(format[4:]))
	align = int(binary.LittleEndian.Uint16(format[12:]))
	channels := int(binary.LittleEndian.Uint16(format[2:]))
	if rate <= 0 || channels <= 0 || align != channels*2 || int(binary.LittleEndian.Uint32(format[8:])) != rate*align {
		return nil, nil, 0, 0
	}
	return
}

func (m *voiceMeeting) captureReferences(raw []byte, segs []meetingSegment, offset float64) {
	if len(m.references) >= 4 {
		return
	}
	format, pcm, rate, align := pcm16WAV(raw)
	if rate == 0 || align == 0 {
		return
	}
	for _, s := range segs {
		if len(m.references) >= 4 {
			break
		}
		known := false
		for _, r := range m.references {
			if r.name == s.Speaker {
				known = true
			}
		}
		if known || s.End-s.Start < 2 {
			continue
		}
		end := math.Min(s.End, s.Start+10)
		isolated := true
		for _, other := range segs {
			if other.Speaker != s.Speaker && overlapSeconds(s.Start, end, other.Start, other.End) > 0 {
				isolated = false
			}
		}
		if !isolated {
			continue
		}
		startSample := int(math.Max(0, s.Start-offset) * float64(rate))
		endSample := int(math.Max(0, end-offset) * float64(rate))
		if endSample > len(pcm)/align {
			endSample = len(pcm) / align
		}
		if endSample-startSample < 2*rate || startSample < 0 || startSample >= endSample {
			continue
		}
		clip := pcm[startSample*align : endSample*align]
		wav := make([]byte, 44+len(clip))
		copy(wav, "RIFF")
		binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
		copy(wav[8:], "WAVEfmt ")
		binary.LittleEndian.PutUint32(wav[16:], 16)
		copy(wav[20:36], format[:16])
		copy(wav[36:], "data")
		binary.LittleEndian.PutUint32(wav[40:], uint32(len(clip)))
		copy(wav[44:], clip)
		m.references = append(m.references, meetingReference{name: s.Speaker, wav: wav})
	}
}
