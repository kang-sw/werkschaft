// Typed bridge to the classic WsHoldConfirm controller shared by dashboard and Studio.
export interface HoldOptions {
  /** Resolved once per gesture, for both readiness and progress. Defaults to 1500 ms. */
  duration?: number | ((el: HTMLElement) => number);
  /** Localized feedback for an eligible early release. Empty text keeps cancellation silent. */
  rejectText?: string | ((el: HTMLElement) => string);
}

/** Hold for controls that compact a running session. */
export const COMPACTION_HOLD_MS = 500;

export interface HoldController {
  sync(): void;
  cancel(): void;
  destroy(): void;
}

interface HoldConfirm {
  attach(el: HTMLElement, options: HoldOptions & {
    canStart?(el: HTMLElement): boolean;
    shouldHold?(el: HTMLElement): boolean;
    onConfirm(el: HTMLElement, held: boolean): void;
  }): HoldController;
}

export function holdConfirm(win: Window): HoldConfirm | undefined {
  return (win as Window & { WsHoldConfirm?: HoldConfirm }).WsHoldConfirm;
}
