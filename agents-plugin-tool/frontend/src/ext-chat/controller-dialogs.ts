import { button, el, field, report, tr } from './api.ts';
import type { Challenge, ChatAPI, Drawer } from './api.ts';
import { accentSelect } from './popover-add.ts';

function openDialog(...content: Node[]): HTMLDialogElement {
  const dialog = el('dialog', 'ec-dialog'); dialog.append(...content); dialog.onclose = () => dialog.remove();
  document.body.append(dialog); dialog.showModal(); return dialog;
}

export function renameDrawer(api: ChatAPI, drawer: Drawer, reload: () => Promise<void>): void {
  const input = el('input'), accent = accentSelect(drawer.accent), error = el('div', 'ec-error'); input.value = drawer.label;
  const save = async (): Promise<void> => {
    try { await api.call('/drawers/' + encodeURIComponent(drawer.drawer_id), 'PATCH', { label: input.value, accent: accent.value }); await reload(); dialog.close(); }
    catch (e) { report(e, error); }
  };
  const dialog = openDialog(field(tr("js.extchat.label"), input), field(tr("js.extchat.accent"), accent), error,
    button(tr("js.extchat.save"), () => { void save(); }), button(tr("js.extchat.close"), () => dialog.close()));
}

export function inspectCapabilities(caps: ReadonlySet<string>): void {
  const list = el('ul'); for (const cap of [...caps].sort()) list.append(el('li', '', cap));
  const dialog = openDialog(el('h3', '', tr("js.extchat.capabilities")), list, button(tr("js.extchat.close"), () => dialog.close()));
}

// The dialog is already closed when submitted() runs, for an answer and for a
// cancelled sign-in alike.
export function authenticate(api: ChatAPI, plugin: string, challenge: Challenge, submitted: () => Promise<void>): void {
  const extension = '/api/extensions/' + encodeURIComponent(plugin);
  const form = el('form'), error = el('div', 'ec-error'), inputs = new Map<string, HTMLInputElement>();
  form.append(el('h3', '', tr("js.extchat.reauth")), el('p', '', challenge.message || ''));
  if (challenge.qr_text) form.append(el('pre', '', challenge.qr_text));
  if (challenge.challenge_asset_blob_id) { const img = el('img', 'ec-image'); img.alt = tr("js.extchat.reauth"); img.src = extension + '/blobs/' + encodeURIComponent(challenge.challenge_asset_blob_id); form.append(img); }
  for (const schema of challenge.fields_schema || []) {
    const input = el('input'); input.type = schema.type === 'password' ? 'password' : 'text'; input.name = schema.key; input.required = !!schema.required;
    input.autocomplete = 'off'; input.placeholder = schema.placeholder || ''; inputs.set(schema.key, input); form.append(field(schema.label || schema.key, input));
  }
  const submit = async (action: string): Promise<void> => {
    try {
      await api.call(extension + '/auth/submit', 'POST', { challenge_id: challenge.challenge_id, action, values: Object.fromEntries([...inputs].map(([k, input]) => [k, input.value])) });
      dialog.close(); await submitted();
    } catch (e) { report(e, error); }
  };
  form.append(error, button(tr("js.extchat.submit"), () => { if (form.reportValidity()) void submit('submit'); }, 'ec-primary'),
    button(tr("js.extchat.cancel"), () => { void submit('cancel'); }), button(tr("js.extchat.close"), () => dialog.close()));
  form.onsubmit = e => { e.preventDefault(); void submit('submit'); };
  const dialog = openDialog(form);
}
