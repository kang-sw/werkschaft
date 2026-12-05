/* Mock adapter: mirrors the real Rig Studio API envelope {ok, data, error}. UI never touches fixtures directly. */
(function () {
  var DB = {
    pack: { id: 'avatar-m2', name: 'AvatarSample M2' },
    clips: [
      { id: 'coffee', name: 'coffee', v: 2, hidden: false, locked: false, dur: 3.35 },
      { id: 'greet', name: 'greet', v: 2, hidden: false, locked: false, dur: 2.0 },
      { id: 'typing', name: 'typing', v: 1, hidden: false, locked: false, dur: 4.2 },
      { id: 'idle', name: 'idle_breath', v: 1, hidden: true, locked: false, dur: 6.0 }
    ],
    keys: {
      coffee: [
        { id: 'k0', t: 0, n: '시작', ch: [0, 1, 2], e: 'linear' },
        { id: 'k1', t: 0.54, n: '손 올림', ch: [1], e: 'inout' },
        { id: 'k2', t: 1.14, n: '컵 잡기', ch: [1, 2], e: 'in' },
        { id: 'k3', t: 2.1, n: '시선', ch: [0], e: 'out' },
        { id: 'k4', t: 3.35, n: '끝', ch: [0, 1, 2], e: 'linear' }
      ]
    },
    library: ['걷기', '인사', '앉기', '손 흔들기', '고개 끄덕임'],
    n: 10
  };
  function clone(x) { return JSON.parse(JSON.stringify(x)); }
  function reply(data, ms, fail) {
    return new Promise(function (res) {
      setTimeout(function () {
        res(fail ? { ok: false, error: { code: 'E_MOCK', message: fail } } : { ok: true, data: clone(data) });
      }, ms == null ? 140 : ms);
    });
  }
  function clip(id) { return DB.clips.filter(function (c) { return c.id === id; })[0]; }
  window.MockApi = {
    failNext: null,
    call: function (method, p) {
      p = p || {};
      var f = this.failNext; this.failNext = null;
      if (f) return reply(null, 120, f);
      switch (method) {
        case 'POST /api/companion/studio/capture':
          try {
            var composite = document.createElement('canvas'); composite.width = composite.height = 1024;
            var ctx = composite.getContext('2d');
            ctx.drawImage(p.snapshot, 0, 0);
            if (p.ink) ctx.drawImage(p.ink, 0, 0);
            var capture = { id: 'capture-' + (++DB.n), dataURL: composite.toDataURL('image/png'), width: 1024, height: 1024, annotated: !!p.ink };
            DB.captures = DB.captures || {}; DB.captures[capture.id] = capture;
            return reply(capture, 0);
          } catch (err) { return reply(null, 0, err.message); }
        case 'POST attach-ref':
          var stored = DB.captures && DB.captures[p.captureId];
          return stored ? reply(stored, 0) : reply(null, 0, 'Capture not found');
        case 'pack.get': return reply(DB.pack, 40);
        case 'pack.switch': DB.pack.name = p.name || DB.pack.name; return reply(DB.pack);
        case 'library.list': return reply(DB.library, 40);
        case 'clip.list': return reply(DB.clips, 60);
        case 'clip.get': return reply({ clip: clip(p.id), keys: DB.keys[p.id] || [] }, 80);
        case 'clip.create':
          var c = { id: 'new' + (++DB.n), name: 'new_clip_' + DB.n, v: 2, hidden: false, locked: false, dur: 3.0 };
          DB.clips.push(c); DB.keys[c.id] = []; return reply(c);
        case 'clip.convert': clip(p.id).v = 2; return reply(clip(p.id));
        case 'clip.patch': Object.assign(clip(p.id), p.patch); return reply(clip(p.id), 100);
        case 'clip.delete':
          DB.clips = DB.clips.filter(function (x) { return x.id !== p.id; });
          return reply({ id: p.id });
        case 'keys.save': DB.keys[p.id] = clone(p.keys); return reply({ saved: p.keys.length }, 260);
        case 'chat.stage4View': return reply({ views: ['정면', '측면', '후면', '상단'], hideProps: !!p.hideProps }, 220);
        case 'chat.send': return reply({ text: p.attached ? '4분할 이미지를 확인했어요. 손 위치가 컵과 겹치는 구간이 보입니다.' : '네, 해당 구간을 살펴볼게요.' }, 600);
      }
      return reply(null, 10, 'unknown method ' + method);
    }
  };
})();
