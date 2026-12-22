package wsagent

import "github.com/kang-sw/devenv/internal/wsinbox"

type passiveReservation struct {
	takes []passiveTake
}

func (p *passiveInput) acceptSteer(reservation *passiveReservation) {
	if reservation != nil {
		p.ack(reservation.takes)
	}
}

// The loop owns both queues. Their lifetime is the reservation: refusal,
// requeue and failed writes release the exact versions simply by dropping
// the steer. A journaled durable steer keeps its takes across process retry.
// passiveInput.ver is shared by all channels and never resets on reopen.
func (c *conv) passiveForSend(whiteboardOnly bool) (string, []passiveTake) {
	if !whiteboardOnly {
		c.passive.clearAdvisory()
	} else if c.passive.hasAdvisoryRevision() {
		rev, ok := c.boardRevision()
		c.passive.dropStaleAdvisory(rev, ok)
	}
	var held map[uint64]bool
	var grantHeld map[uint64]bool
	hold := func(reservation *passiveReservation) {
		if reservation == nil {
			return
		}
		if held == nil {
			held = make(map[uint64]bool, len(reservation.takes))
		}
		for _, t := range reservation.takes {
			held[t.ver] = true
			if t.grantSeq != 0 {
				if grantHeld == nil {
					grantHeld = map[uint64]bool{}
				}
				grantHeld[t.grantSeq] = true
			}
		}
	}
	for _, steer := range c.steered {
		hold(steer.passive)
	}
	for _, steer := range c.rec.DurableSteers {
		hold(steer.passive)
	}
	// Staged capability-grant removal notices live on the permission
	// selection (they survive parking); render them here and acknowledge
	// exactly the seqs this send accepted, like every other take.
	c.passive.setGrantAck(func(seqs []uint64) { c.r.ackGrantRemovalNotices(c.id, c.dir, seqs) })
	block, takes := c.passive.renderForBoard(c.openGen(), boardAdvisory(c.rec.BoardSidecarEnabled), held)
	if grantBlock, grantTakes := c.r.renderGrantRemovalNotices(c.id, c.dir, c.openGen(), grantHeld); grantBlock != "" {
		if block != "" {
			block += "\n\n"
		}
		block += grantBlock
		takes = append(takes, grantTakes...)
	}
	return block, takes
}

// Only a direct user inbox steer carries passive context. General steer
// helpers also serve mail, workers and internal prompts.
func (c *conv) passiveSteer(text string, recs []wsinbox.Record) (string, *passiveReservation) {
	if !c.rec.Lead {
		return text, nil
	}
	for _, rec := range recs {
		e := rec.Entry
		if !e.Steer || e.SystemNotice || !userOriginEntry(e) || e.Text() == "" {
			continue
		}
		if block, takes := c.passiveForSend(c.rec.WhiteboardOnly); block != "" {
			return block + "\n\n" + text, &passiveReservation{takes: takes}
		}
		break
	}
	return text, nil
}
