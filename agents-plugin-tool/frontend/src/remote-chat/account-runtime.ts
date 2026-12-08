import { RemoteRelayHostAdapter } from "./adapters.ts";
import type { RemoteChatBroker } from "./broker.ts";
import type { HostRecord } from "./types.ts";

export async function connectAccountHost(broker: RemoteChatBroker, host: HostRecord): Promise<void> {
  const adapter = new RemoteRelayHostAdapter(host, { persistHost: (record, expected, current) => broker.store.putHostProgress(record, expected, current) });
  await broker.addAdapter(adapter);
  if (host.status === "paired") adapter.connect();
}
export function watchAccountDiscovery(broker: RemoteChatBroker, doc: Document, report: (error: unknown) => void): () => void {
  let stopped = false;
  const sync = () => { void broker.accounts.sync().catch(error => { if (!stopped) report(error); }); };
  const visible = () => { if (doc.visibilityState === "visible") sync(); };
  doc.addEventListener("visibilitychange", visible);
  sync();
  return () => { stopped = true; doc.removeEventListener("visibilitychange", visible); };
}
