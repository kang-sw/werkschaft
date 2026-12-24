import { el, tr } from './api.ts';
import { copyText } from './clipboard.ts';
import { CopyFeedback } from './mail-export-html.ts';
import { label, Menu } from './mail-list-dom.ts';

export type PersonField = 'sender' | 'to' | 'cc' | 'participant';
export interface PersonHost { searchPerson(field: PersonField, value: string): void; readonly searchAll?: ((text: string) => void) | undefined }
export function parsePerson(text: string): { name: string; address: string } {
  const value = text.trim(), match = /^(.*?)<([^<>]+)>$/.exec(value);
  if (match) return { name: match[1]!.trim().replace(/^"(.*)"$/, '$1'), address: match[2]!.trim() };
  return value.includes('@') ? { name: '', address: value } : { name: value, address: '' };
}

/** Only the visible chip exists until its menu is opened. */
export class PersonMenu extends Menu {
  // Copying closes the menu, and a closed <details> hides its content, so the result is announced beside it.
  readonly root = el('span', 'em-person');
  private readonly feedback = el('span', 'em-person-feedback');
  private readonly copyState: CopyFeedback;
  constructor(text: string, view: PersonHost, className = '') {
    const person = parsePerson(text), value = person.address || person.name;
    super(text, 'em-person-menu ' + className, () => {
      this.body.replaceChildren(
        ...([
          ['sender', tr("js.extchat.mail_person_sender")], ['to', tr("js.extchat.mail_person_to")],
          ['cc', tr("js.extchat.mail_person_cc")], ['participant', tr("js.extchat.mail_person_any")],
        ] as const).map(([field, title]) => this.item(title, () => view.searchPerson(field, value))),
        ...(view.searchAll ? [this.item(tr("js.extchat.mail_person_everywhere"), () => view.searchAll!(value))] : []),
        ...(person.address ? [this.item(tr("js.extchat.mail_person_copy"), () => { void this.copyState.trigger(() => person.address, copyText); })] : []),
      );
      this.body.showPopover();
    });
    if (className === 'em-msg-sender-name' && person.name && person.address) {
      this.summary.firstElementChild!.textContent = person.name; this.summary.append(el('span', 'em-msg-sender-email', '<' + person.address + '>'));
    }
    label(this.summary, tr("js.extchat.mail_person_menu", text));
    this.body.setAttribute('popover', 'manual'); this.root.append(this.host, this.feedback);
    this.copyState = new CopyFeedback({
      status: this.feedback,
      copiedLabel: tr("js.extchat.mail_copied"),
      failedLabel: tr("js.extchat.mail_copy_failed"),
      active: () => this.host.isConnected,
    });
    this.host.addEventListener('toggle', () => { if (!this.host.open) this.body.hidePopover(); });
  }
  override close(): void { this.body.hidePopover(); this.copyState.clear(); super.close(); }
  dispose(): void { this.copyState.dispose(); this.body.hidePopover(); super.close(); }
}
