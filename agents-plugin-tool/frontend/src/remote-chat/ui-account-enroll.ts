import { createAccountDiscovery } from "./account-runtime.ts";
import type { AccountDiscoveryOptions } from "./account-runtime.ts";
import { redeemPairingURI, RemoteRequestError } from "./adapters.ts";
import type { LocalDaemonHostAdapter } from "./adapters.ts";
import type { RemoteChatBroker } from "./broker.ts";
import { button, el, setText } from "./ui-dom.ts";
import { pairingScopeDefaults } from "./ui-serve-pairing-scope.ts";
import { formatRemoteError } from "./ui-strings.ts";
import type { Translate } from "./ui-strings.ts";

export interface AccountEnrollmentOptions {
  doc: Document;
  t: Translate;
  broker: RemoteChatBroker;
  report: (error: unknown) => void;
  /** Whether the drawer starts visible; `setVisible(true)` after hidden re-syncs accounts. */
  visible: boolean;
  /** Desktop only: the local daemon whose approver membership enables one-click enrollment. */
  local?: LocalDaemonHostAdapter;
  redeem?: typeof redeemPairingURI;
  discovery?: AccountDiscoveryOptions;
}

type EnrollState = "none" | "offer" | "busy" | "done" | "error";

/**
 * Account discovery for the shell plus the Desktop one-click enrollment banner.
 * The banner sits beside the Address Book (never inside its keyed children) and offers
 * enrollment only when the local daemon is an active approver host of an account that
 * already has an active device and this browser is not yet an active member (approver: false).
 */
export function createAccountEnrollment(options: AccountEnrollmentOptions) {
  const { doc, t, broker, local } = options;
  const redeem = options.redeem ?? redeemPairingURI;
  const discovery = createAccountDiscovery(broker, doc, options.report, options.discovery);
  const controller = new AbortController(); const signal = controller.signal;
  const element = el(doc, "section", "rc-enroll-banner"); element.hidden = true;
  const status = el(doc, "p", "rc-enroll-status"); status.setAttribute("role", "status");
  const action = button(doc, t("이 PC를 계정 디바이스로 등록"), () => { void enroll(); }, "rc-primary");
  element.append(el(doc, "strong", "rc-enroll-title", t("이 PC를 계정 디바이스로 등록")),
    el(doc, "p", "rc-enroll-hint", t("한 번 등록하면 같은 계정의 모든 서버가 주소록에 자동으로 나타납니다.")), action, status);
  let state: EnrollState = "none"; let active = false; let visible = options.visible;
  let accountId = ""; let checks = 0;
  const busy = () => state === "busy";
  function set(next: EnrollState, text = "") {
    state = next; element.dataset.state = next; setText(status, text);
    action.hidden = next === "done"; action.disabled = next === "busy";
    element.hidden = !active || next === "none";
  }
  async function enrolled(id: string): Promise<boolean> {
    if (!(await broker.accounts.accountIds()).includes(id)) return false;
    return !!(await broker.accounts.status(id)).own?.active;
  }
  /** Re-derive the offer; busy enrollment and a newer check win over a stale one. */
  async function check() {
    if (!local || busy()) return;
    const current = ++checks;
    let offer = "";
    try {
      const view = await local.api.account.status(signal);
      const defaults = pairingScopeDefaults(view, local.hostId);
      // Account scope needs this host as an active approver; approver === false means an active device exists ((7383)).
      if (view.state === "member" && view.account_id && defaults.scope === "account" && !defaults.approver
        && !await enrolled(view.account_id)) offer = view.account_id;
    } catch { /* Unavailable account status keeps manual pairing as the only path. */ }
    // An enrollment started while the status was loading owns the banner now.
    if (signal.aborted || current !== checks || busy()) return;
    accountId = offer;
    set(offer ? "offer" : "none");
  }
  async function enroll() {
    if (!local || busy() || !accountId) return;
    const id = accountId; checks++;
    set("busy", t("계정 디바이스로 등록하는 중…"));
    try {
      const pairing = await local.api.createPairing(signal, { scope: "account", approver: false });
      if (pairing.account_pairing?.scope !== "account") throw new RemoteRequestError(409, "account_pairing_unavailable");
      const name = broker.listHosts().find((h) => h.host_id === local.hostId)?.host_name?.trim();
      const host = await redeem(pairing.pair_uri, { accountService: broker.accounts, deviceLabel: name ? `${t("데스크톱")} · ${name}` : t("데스크톱"), deviceKind: "desktop", signal });
      // redeemPairingURI swallows account verification failures; a host-only record is not an enrollment.
      if (host.account_id !== id) throw new Error(t("계정 디바이스 등록을 확인하지 못했습니다. 다시 시도하세요."));
      if (signal.aborted) return;
      set("done", t("이 PC가 계정 디바이스로 등록되었습니다. 같은 계정의 서버가 주소록에 곧 나타납니다."));
      if (visible) void discovery.burst(id).catch(options.report);
    } catch (cause) {
      if (signal.aborted) return;
      set("error", cause instanceof RemoteRequestError && cause.code === "account_pairing_unavailable"
        ? t("지금은 이 PC를 계정 기기로 페어링할 수 없습니다. PC 추가로 페어링하세요.") : formatRemoteError(cause, t));
    }
  }
  return {
    element,
    /** Address Book tab shown or hidden; each opening re-checks the offer. */
    setActive(next: boolean) {
      const opened = next && !active; active = next;
      element.hidden = !active || state === "none";
      if (opened) void check();
    },
    /** Drawer visibility: opening syncs accounts (throttled); hiding cancels pending burst retries. */
    setVisible(next: boolean) {
      const opened = next && !visible; visible = next;
      if (opened) discovery.refresh(); else if (!next) discovery.pause();
    },
    /** Exposed for tests and callers that need to await the current offer. */
    check,
    destroy() { controller.abort(); discovery.stop(); element.remove(); },
  };
}
