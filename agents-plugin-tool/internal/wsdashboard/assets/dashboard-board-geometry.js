  // Immutable reading geometry. Offsets use the scrollport's viewport origin;
  // designated card coordinates use the board region's scroll-content origin.
  function boardFreezeReading(saved) {
    if (!saved) return null;
    function ref(r) {
      var copy = Object.assign({}, r);
      copy.refs = Object.freeze((r.refs || []).map(function (k) { return Object.freeze(Object.assign({}, k)); }));
      return Object.freeze(copy);
    }
    return Object.freeze(Object.assign({}, saved, {
      primary: ref(saved.primary), next: Object.freeze(saved.next.map(ref)), previous: Object.freeze(saved.previous.map(ref))
    }));
  }
  function boardMapReading(saved, transform, top) {
    if (!saved) return null;
    return boardFreezeReading(Object.assign({}, saved, { primary: transform(saved.primary),
      next: saved.next.map(transform), previous: saved.previous.map(transform), top: top }));
  }
  function boardShiftReference(r, shift, y) {
    return Object.assign({}, r, { offset: r.offset + shift,
      cardOffset: typeof r.cardOffset === "number" ? r.cardOffset + shift : r.cardOffset, y: y,
      refs: (r.refs || []).map(function (k) { return Object.assign({}, k, { offset: k.offset + shift }); }) });
  }
  function boardProjectReading(saved, positions, top) {
    return boardMapReading(saved, function (r) {
      var y = positions.get(r.node);
      var shift = (typeof y === "number" && typeof r.y === "number" ? y - r.y : 0) - (top - saved.top);
      return boardShiftReference(r, shift, typeof y === "number" ? y : r.y);
    }, top);
  }
