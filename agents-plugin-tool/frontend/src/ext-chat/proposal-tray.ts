import { button, el, field, report, tr } from './api.ts';
import type { ChatAPI, Proposal } from './api.ts';
import { KeyedList } from './state.ts';
export class ProposalTray {
  readonly host = el('section','ec-proposals');
  readonly list = new KeyedList<Proposal>(this.host);
  readonly api: ChatAPI;
  constructor(api: ChatAPI) { this.api = api; this.host.setAttribute('aria-label',tr("js.extchat.proposals")); }
  update(rows: Proposal[]): void {
    const pending = rows.filter(p=>['draft_saved','awaiting_owner_approval','failed'].includes(p.status)); this.host.hidden = !pending.length;
    this.list.update(pending,p=>p.proposal_id,p=>this.render(p));
  }
  render(p: Proposal): HTMLElement {
    const row = el('article','ec-proposal'); row.dataset.proposal = p.proposal_id;
    const header=el('header','ec-proposal-header');header.append(el('strong','',tr(p.mode === 'approval' ? "js.extchat.approval" : "js.extchat.draft")),el('small','',p.proposer_label));row.append(header);
    const error = el('div','ec-error',p.error_text), payload = structuredClone(p.payload), editor = el('textarea');
    editor.value = String(payload[p.kind === 'reaction' ? 'emoji' : 'text_md'] || '');
    editor.setAttribute('aria-label',tr("js.extchat.edit"));
    row.append(editor);
    if (p.kind === 'message' && payload.mail_meta && typeof payload.mail_meta === 'object') {
      const meta = payload.mail_meta as Record<string,unknown>;
      for (const [key,label] of [['subject',"js.extchat.subject"],['to',"js.extchat.to"],['cc',"js.extchat.cc"],['bcc',"js.extchat.bcc"]] as const) {
        const input = el('input'); input.value = Array.isArray(meta[key]) ? meta[key].join(', ') : String(meta[key] || '');
        input.oninput = ()=>{ meta[key] = key === 'subject' ? input.value : input.value.split(',').map(s=>s.trim()).filter(Boolean); }; row.append(field(tr(label),input));
      }
    }
    let busy = false;
    const action = (kind: string): void => {
      if (busy) return; busy = true; approve.disabled = dismiss.disabled = true;
      void (async()=>{
        if (kind === 'approve') { payload[p.kind === 'reaction' ? 'emoji' : 'text_md'] = editor.value; await this.api.call('/proposals/' + encodeURIComponent(p.proposal_id),'PATCH',{payload}); }
        await this.api.call('/proposals/' + encodeURIComponent(p.proposal_id) + '/' + kind,'POST',{});
        this.list.nodes.get(p.proposal_id)?.node.remove(); this.list.nodes.delete(p.proposal_id);
      })().catch(e=>report(e,error)).finally(()=>{busy=false; approve.disabled=dismiss.disabled=false;});
    };
    const approve = button(tr("js.extchat.approve"),()=>action('approve'),'ec-primary'), dismiss = button(tr("js.extchat.dismiss"),()=>action('dismiss'));
    const actions=el('div','ec-proposal-actions');actions.append(approve,dismiss);row.append(actions,error); return row;
  }
}
