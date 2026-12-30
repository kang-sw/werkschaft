// Private owner prompts are not board cards. In particular, the card framework
// must never snapshot a pending path or restore a decision from browser storage.
export interface ConfirmRequest { id: string; kind: 'confirm'; focus: boolean }
interface Target {
  request_id: string;
  resolved_path: string;
  target_kind: 'file' | 'dir';
  expires_at: string;
  line?: number;
}
export interface ConfirmHost {
  document?: Document;
  wsT?(key: string): string;
  WsToast?: { show(text: string, options: { kind: 'warn' }): void };
}
type Action = 'approve' | 'dismiss';
type Problem = 'failed' | 'expired' | 'moved';
// Double-quoted literals: wsi18n's key-usage scanner reads only those.
const problemKeys: Record<Problem, string> = {
  failed: "js.card.confirm.failed",
  expired: "js.card.confirm.expired",
  moved: "js.card.confirm.moved",
};
const route = '/api/card-open/confirm';
const limit = 16; // The hub keeps at most this many pending requests per lead.

function validTarget(value: unknown, id: string): value is Target {
  if (!value || typeof value !== 'object') return false;
  const { request_id, resolved_path: path, target_kind: kind, line, expires_at } = value as Partial<Target>;
  return request_id === id && typeof path === 'string' && path.length <= 8192 &&
    /^(?:\/(?!\/)|[a-zA-Z]:[\\/])/.test(path) && !path.includes('\0') &&
    (kind === 'file' || kind === 'dir') &&
    (line === undefined || (kind === 'file' && Number.isSafeInteger(line) && line > 0)) &&
    typeof expires_at === 'string' && Number.isFinite(Date.parse(expires_at));
}

export function createConfirmations(host: () => ConfirmHost,
    open: (target: Target, focus: boolean) => void, remember: (id: string) => void) {
  const pending = new Map<string, () => void>();
  let stack: HTMLElement | undefined;

  function reset() {
    for (const dispose of pending.values()) dispose();
  }

  function show({ id, focus }: ConfirmRequest, current: () => boolean) {
    if (pending.has(id) || !current()) return;
    const { document: doc, wsT, WsToast } = host();
    if (!doc || !wsT) return;
    if (pending.size >= limit) pending.values().next().value!();

    const controller = new AbortController();
    const { signal } = controller;
    const options: RequestInit = { mode: 'same-origin', credentials: 'same-origin', cache: 'no-store', redirect: 'error', signal };
    let card: HTMLElement | undefined;
    let timer: number | undefined;
    let sending = false;
    pending.set(id, dispose);

    function dispose() {
      if (signal.aborted) return;
      controller.abort();
      clearTimeout(timer);
      pending.delete(id);
      card?.remove();
      if (!pending.size) {
        stack?.remove();
        stack = undefined;
      }
    }

    function live(): boolean {
      if (!current()) dispose();
      return !signal.aborted;
    }

    const t = wsT;
    function finish(problem?: Problem) {
      if (!live()) return;
      dispose();
      if (problem !== 'failed') remember(id);
      if (problem) WsToast?.show(t(problemKeys[problem]), { kind: 'warn' });
    }

    async function request(action?: Action) {
      const response = action
        ? await fetch(route + '/' + action, { ...options, method: 'POST',
            headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ request_id: id }) })
        : await fetch(route + '?request_id=' + encodeURIComponent(id), options);
      if (!live()) return;
      if (action === 'dismiss' && response.status === 204) return finish();
      if (response.status === 409) return finish('moved');
      if (response.status === 410) return finish('expired');
      if (response.status !== 200 || action === 'dismiss') return finish('failed');
      const value: unknown = await response.json();
      if (!live()) return;
      if (!validTarget(value, id)) return finish('failed');
      if (Date.parse(value.expires_at) <= Date.now()) return finish('expired');
      return value;
    }

    function render(target: Target, doc: Document) {
      const expires = Date.parse(target.expires_at);
      function expiry() {
        clearTimeout(timer);
        if (!live() || sending || doc.hidden) return;
        const remaining = expires - Date.now();
        if (remaining <= 0) return finish('expired');
        timer = window.setTimeout(expiry, Math.min(remaining, 0x7fffffff));
      }

      const root = card = doc.createElement('div');
      root.className = 'ws-card-confirm';
      root.setAttribute('data-ws-dom-exclude', '1');
      root.setAttribute('role', 'group');
      const question = doc.createElement('strong');
      question.textContent = t(target.target_kind === 'dir' ? "js.card.confirm.dir" : "js.card.confirm.file");
      const path = doc.createElement('code');
      path.textContent = target.resolved_path;
      root.append(question, path);

      function button(action: Action, label: string) {
        const el = doc.createElement('button');
        el.setAttribute('data-ws-dom-exclude', '1');
        el.type = 'button';
        el.className = 'ws-card-confirm-' + action;
        el.textContent = t(label);
        el.addEventListener('click', event => {
          if (event.isTrusted !== true || sending || !live() || !root.isConnected) return;
          if (expires <= Date.now()) return finish('expired');
          sending = approve.disabled = dismiss.disabled = true;
          clearTimeout(timer);
          request(action).then(approved => {
            if (!approved || !live()) return;
            if (approved.resolved_path !== target.resolved_path || approved.target_kind !== target.target_kind ||
                approved.line !== target.line) return finish('moved');
            open(approved, focus);
            finish();
          }).catch(() => finish('failed'));
        }, { signal });
        return el;
      }
      const approve = button('approve', "js.card.confirm.open");
      const dismiss = button('dismiss', 'js.dc.confirm.dismiss');
      root.append(approve, dismiss);
      if (!stack) {
        stack = doc.createElement('div');
        stack.className = 'ws-card-confirm-stack';
        stack.setAttribute('data-ws-dom-exclude', '1');
        stack.setAttribute('aria-live', 'polite');
        doc.body.append(stack);
      }
      stack.append(root);
      doc.addEventListener('visibilitychange', expiry, { signal });
      expiry();
    }
    void request().then(target => {
      if (target && live()) render(target, doc);
    }).catch(() => finish('failed'));
  }

  return { show, reset };
}
