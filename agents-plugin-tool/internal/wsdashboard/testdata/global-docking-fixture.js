// Run in a mounted dashboard frame. These two local notebooks use the
// singleton store contract. A drawer target uses { drawer_id } instead.
(() => {
  const style = document.createElement('style');
  style.textContent = `
    .example-drawer { position:fixed; z-index:var(--z-panels); right:16px; top:64px; width:540px;
      border-radius:var(--wb-radius); background:var(--wb-card); box-shadow:var(--wb-shadow-hi); }
    .example-notes { container-type:inline-size; position:relative; width:100%; min-width:0;
      box-sizing:border-box; color:var(--wb-fg); font:14px/1.5 var(--wb-sans); }
    .example-notes button { position:absolute; right:16px; top:12px; background:var(--wb-primary);
      color:var(--wb-primary-fg); padding:4px 12px; border:0; border-radius:6px; }
    .example-notes div:not([hidden]) { display:grid; grid-template-columns:minmax(0, 1fr); padding:16px; gap:16px; }
    .example-notes strong { grid-column:1/-1; }
    .example-notes ol { height:180px; overflow:auto; margin:0; color:var(--wb-muted-fg); }
    .example-notes textarea { min-width:0; min-height:96px; resize:none; border:0; padding:12px;
      border-radius:10px; background:var(--wb-muted); color:inherit; font:inherit; }
    .example-notes textarea:focus { outline:2px solid var(--wb-primary); }
    @container (min-width:600px) {
      .example-notes div:not([hidden]) { grid-template-columns:2fr 3fr; }
    }`;
  document.head.append(style);

  const cards = window.WsCards;
  const notes = ['Field', 'Studio'].map(title => ({
    kind: 'tracker', title: title + ' notes', data: { store_id: title },
  }));
  const counts = { mounted: 0, shown: 0, hidden: 0, resumed: 0, released: 0, updates: 0, unmounted: 0 };
  const feed = new EventTarget();
  let current;

  function attach(view, host) {
    view.host = host;
    view.move.textContent = host.mode === 'global' ? 'Float' : 'Dock';
    if (view.root.isConnected && host.body.moveBefore) host.body.moveBefore(view.root, null);
    else host.body.append(view.root);
  }

  function selectStore(view, id) {
    view.target = notes.find(n => n.data.store_id === id);
    for (const pane of view.panes) pane.hidden = pane.dataset.store !== id;
  }

  const adapter = {
    drawer() {
      const body = document.createElement('aside');
      body.className = 'example-drawer';
      document.body.append(body);
      return { mode: 'drawer', body, release: () => body.remove() };
    },
    mount(host, target) {
      const root = document.createElement('section');
      root.className = 'example-notes';
      const move = document.createElement('button');
      move.type = 'button';
      root.append(move);
      // Two bounded subviews retain their own native edit and scroll state.
      const panes = notes.map(note => {
        const pane = document.createElement('div');
        pane.dataset.store = note.data.store_id;
        const title = document.createElement('strong');
        title.textContent = note.title;
        const list = document.createElement('ol');
        for (let i = 1; i <= 40; i++) {
          const item = document.createElement('li');
          item.textContent = 'Observation ' + i;
          list.append(item);
        }
        const draft = document.createElement('textarea');
        draft.setAttribute('aria-label', note.title + ' draft');
        draft.placeholder = 'Write a note';
        pane.append(title, list, draft);
        root.append(pane);
        return pane;
      });
      const view = { root, panes, move };
      move.onclick = () => {
        view.pending = view.host.mode === 'global' ? cards.floatGlobal(view.target) : cards.dockGlobal(view.target);
      };
      selectStore(view, target.data.store_id);
      attach(view, host);
      counts.mounted++;
      current = view;
      return view;
    },
    selectStore,
    focus(view) { view.root.querySelector('[data-store]:not([hidden]) textarea').focus({ preventScroll: true }); },
    detach(view, source) { return view.host === source ? view : false; },
    attach,
    shown() { counts.shown++; },
    hidden() { counts.hidden++; },
    resume(view) {
      // All renderer work belongs to this lease. The shared feed stays live.
      const update = () => { counts.updates++; };
      const size = new ResizeObserver(([entry]) => { view.width = entry.contentRect.width; });
      size.observe(view.root);
      feed.addEventListener('update', update);
      counts.resumed++;
      return () => {
        size.disconnect();
        view.width = undefined;
        feed.removeEventListener('update', update);
        counts.released++;
      };
    },
    unmount(view) {
      view.move.onclick = null;
      view.root.remove();
      counts.unmounted++;
      current = null;
    },
  };

  if (!cards.registerGlobalKind('tracker', adapter)) throw new Error('Cannot register example adapter');
  function register(note) {
    const unregister = cards.registerGlobalTarget(note);
    if (!unregister) throw new Error('Cannot register ' + note.title);
    return unregister;
  }
  const releases = notes.map(register);
  window.dockingExample = {
    counts, notes, get current() { return current; },
    publish: () => feed.dispatchEvent(new Event('update')),
    withdraw: () => releases[0](),
    restore: () => { releases[0] = register(notes[0]); },
  };
})();
