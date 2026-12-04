// Self-contained for Playwright page.evaluate and the deterministic DOM fixture.
function probeRailPassThrough({ rid } = {}) {
  const rlist = document.getElementById('rlist');
  const slot = document.getElementById('rail-companion-slot').getBoundingClientRect();
  const laptop = document.querySelector('.ws-companion-laptop-hit').getBoundingClientRect();
  const stage = window.WsCompanion.debugStage();
  const body = stage.projectedBounds;
  const bodyLeft = Number.isFinite(body?.viewportX) ? body.viewportX : stage.hitBox.x + (body?.x || 0);
  const bodyTop = Number.isFinite(body?.viewportY) ? body.viewportY : stage.hitBox.y + (body?.y || 0);
  const upperLimit = Math.min(laptop.top - 8, slot.top + slot.height * 0.65);
  const rows = Array.from(rlist.querySelectorAll(':scope > section.rws .rs'));
  const behindRows = rows.filter(row => {
    const r = row.getBoundingClientRect();
    return r.height > 0 && r.bottom > slot.top + 8 && r.top < upperLimit;
  });
  const result = {
    overflowPx: rlist.scrollHeight - rlist.clientHeight,
    scrollTop: rlist.scrollTop, behindCount: behindRows.length, bodyHit: stage.bodyHit,
    targetRid: '', probePt: null, hitTag: '', hitOk: false, hitComp: false, candidates: [], links: [],
    bodyBounds: body ? { left: bodyLeft, top: bodyTop, width: body.width, height: body.height } : null,
    slotCenterX: Math.floor(slot.left + slot.width * 0.5), slotUpperY: Math.floor(slot.top + 42)
  };
  for (const row of behindRows) {
    if (row.classList.contains('cur') || (rid && row.dataset.rid !== rid)) continue;
    // .rl has intrinsic width; .drtail fills its first line and .drmsg is
    // another full-width navigation link. Every one can expose safe pixels.
    for (const link of row.querySelectorAll('a[href]')) {
      if (link.closest('.rs') !== row || link.getAttribute('href') !== '/s/' + row.dataset.rid) continue;
      const lr = link.getBoundingClientRect();
      if (rid) result.links.push({ rid: row.dataset.rid, className: link.className,
        left: lr.left, top: lr.top, width: lr.width, height: lr.height });
      // Keep the narrow clear strip above the head eligible. A larger slot
      // inset can leave only the right edge, which hover actions occupy.
      const y0 = Math.ceil(Math.max(slot.top + 2, lr.top + 2));
      const y1 = Math.floor(Math.min(upperLimit - 2, lr.bottom - 2));
      const x0 = Math.ceil(Math.max(slot.left + 2, lr.left + 2));
      const x1 = Math.floor(Math.min(slot.right - 2, lr.right - 2));
      const safe = [];
      for (let y = y0; y <= y1; y += 2) for (let x = x0; x <= x1; x += 2) {
        const bodyGap = body ? Math.max(bodyLeft - x, x - bodyLeft - body.width,
          bodyTop - y, y - bodyTop - body.height) : Infinity;
        if (bodyGap <= 4) continue;
        const hitEl = document.elementFromPoint(x, y);
        if (!hitEl || hitEl.closest('a[href]') !== link) continue;
        const clearance = Math.min(x - lr.left, lr.right - x, y - lr.top, lr.bottom - y,
          x - slot.left, slot.right - x, y - slot.top, upperLimit - y, bodyGap - 4);
        safe.push({ x, y, rid: row.dataset.rid, clearance, hitTag: hitEl.tagName });
      }
      // Bound each link independently: an early row must not starve later
      // rows, and points with the most room survive small hover shape shifts.
      safe.sort((a, b) => b.clearance - a.clearance);
      const picks = [];
      for (const point of safe) {
        if (picks.some(p => Math.hypot(p.x - point.x, p.y - point.y) < 6)) continue;
        picks.push(point);
        if (picks.length === 3) break;
      }
      result.candidates.push(...picks);
    }
  }
  const first = result.candidates[0];
  if (first) {
    result.probePt = { x: first.x, y: first.y };
    result.targetRid = first.rid;
    result.hitTag = first.hitTag;
    result.hitOk = true;
  }
  return result;
}
module.exports = { probeRailPassThrough };
