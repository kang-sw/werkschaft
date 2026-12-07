import type { HostAdapter } from "./adapters.ts";
import type { ContactSession, MemberRef } from "./types.ts";

export async function prepareConversationMembers(members: MemberRef[], context: {
  contact(member: MemberRef): ContactSession | undefined;
  adapter(id: string): HostAdapter | undefined;
  save(contact: ContactSession): Promise<void>;
  changed(hostId: string): void;
}): Promise<void> {
  for (const member of members) {
    const contact = context.contact(member);
    const adapter = context.adapter(member.host_id);
    if (!contact || contact.status === "stopped" || contact.turn_state === "stopped"
      || contact.delivery_mode === "stopped" || contact.delivery_mode === "ineligible") throw new Error("Session is unavailable");
    if (adapter?.isLocal && contact.binding_mode === "unbound") {
      if (!adapter.setSessionBinding) throw new Error("Local session binding is unavailable");
      const entry = await adapter.setSessionBinding(member.session_reply_id, "local_only");
      if (entry.binding_mode !== "local_only") throw new Error("Local session binding was not applied");
      await context.save({ ...entry, host_id: member.host_id });
      context.changed(member.host_id);
    }
  }
}
