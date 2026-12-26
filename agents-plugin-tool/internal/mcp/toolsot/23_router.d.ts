// Full wire descriptions and schema metadata; edit here, then run go generate.
declare namespace ws {
  namespace router {
    /**
     * Only for a read-only explorer answering a routed user request. Hands the request you are answering to your owning lead once, when it needs edits, decisions, execution or the lead's conversation context. The server attaches the user's original request; summary and note are optional context for the lead. status is sent on the first delivery, already_escalated on a repeat call (both with delivery_id), failed when the delivery could not be written, or unavailable when this request cannot be escalated. On failed or unavailable, answer the request yourself.
     * @tier 2
     * @brief Hand the routed request you are answering to your owning lead once.
     * @additionalProperties false
     */
    function escalate_to_lead(args: {
      /**
       * Your ws session key.
       * @wireOmit
       */
      session_key: string;
      /**
       * One-line gist for the lead.
       */
      summary?: string;
      /**
       * Short context for the lead: what the request needs and what you found.
       */
      note?: string;
    }): { escalated: boolean; status: "sent" | "already_escalated" | "failed" | "unavailable"; delivery_id?: string };
  }
}
