import { infoTip } from "./lib/info-tooltip.ts";
import { layoutSchedulerFor } from "./lib/layout-scheduler.ts";
import { watchModelLayout } from "./lib/model-picker-layout.ts";
import { modelList, modelRow, modelValue, type ModelOption } from "./lib/model-picker-rows.ts";
import type { ModelChoice, ModelPicker, ModelPickerOptions } from "./lib/model-picker-types.ts";

// Shared classic entry for Dashboard and Settings.
if (typeof window !== "undefined") window.WsInfoTip = infoTip;

type Trigger = HTMLButtonElement | HTMLInputElement;
interface Popup {
  trigger: Trigger;
  element: HTMLElement;
  refresh(choices: readonly ModelChoice[], reset: boolean): void;
  keydown(event: KeyboardEvent): void;
  close(): void;
  dispose(): void;
}

const active = new WeakMap<Document, Popup>();
let sequence = 0;

export function owns(owner: HTMLElement, target: EventTarget | null): boolean {
  const popup = active.get(owner.ownerDocument);
  return !!popup && owner.contains(popup.trigger) && target instanceof owner.ownerDocument.defaultView!.Node
    && popup.element.contains(target);
}

function attribute(node: HTMLElement, name: string, value: string | null) {
  if (node.getAttribute(name) === value) return;
  if (value === null) node.removeAttribute(name);
  else node.setAttribute(name, value);
}

export function attach(trigger: Trigger, options: ModelPickerOptions): ModelPicker {
  const doc = trigger.ownerDocument;
  const win = doc.defaultView!;
  const input = trigger instanceof win.HTMLInputElement ? trigger : null;
  const { tr, anchor = trigger, toggle } = options;
  const id = "ws-model-list-" + ++sequence;
  const lifetime = new win.AbortController();
  const { signal } = lifetime;
  let popup: Popup | undefined;
  let suppressed = false;
  let showAll = false;

  function disabled() {
    return trigger.disabled || input?.readOnly || trigger.matches(":disabled");
  }

  function expanded(open: boolean) {
    for (const node of [trigger, toggle]) {
      if (!node) continue;
      attribute(node, "aria-expanded", String(open));
      attribute(node, "aria-controls", open ? id : null);
      if (!open) attribute(node, "aria-activedescendant", null);
    }
  }

  function drawButton(choice?: ModelChoice) {
    if (input) return;
    const row = choice && modelRow(choice, tr);
    const name = row?.primary || trigger.value || tr("js.sup.default");
    const title = row?.title || name;
    if (trigger.textContent !== name) trigger.textContent = name;
    attribute(trigger, "title", title);
    attribute(trigger, "aria-label", options.label + " · " + title);
  }

  function refresh(reset = false) {
    if (signal.aborted) return;
    const off = disabled();
    if (toggle && toggle.disabled !== off) toggle.disabled = off;
    if (off || !trigger.isConnected) close(false);
    if (input && !popup) return;
    const choices = options.choices();
    if (!input) drawButton(choices.find(choice => modelValue(choice) === trigger.value));
    popup?.refresh(choices, reset);
  }

  function focusTrigger() {
    if (signal.aborted || !trigger.isConnected || disabled()) return;
    suppressed = true;
    try { trigger.focus({ preventScroll: true }); }
    finally { suppressed = false; }
  }

  function close(restoreFocus = false): boolean {
    if (!popup) return false;
    const old = popup;
    popup = undefined;
    active.delete(doc);
    expanded(false);
    old.dispose();
    options.onClose?.(old.element);
    if (restoreFocus) focusTrigger();
    return true;
  }

  function pick(row: ModelOption) {
    if (!popup || disabled() || !trigger.isConnected) return;
    trigger.value = row.value;
    drawButton(row.choice);
    close(true);
    // Adapters may synchronously dispatch input and change after a pick.
    suppressed = true;
    try { options.onPick(row.value, row.choice); }
    finally { suppressed = false; }
  }

  function open(all = true, initial = "") {
    if (signal.aborted || suppressed || disabled() || doc.hidden || !trigger.isConnected || !anchor.isConnected) return;
    showAll = all;
    if (popup) {
      refresh(true);
      return;
    }
    const scheduler = layoutSchedulerFor(win);
    if (!scheduler) return;
    active.get(doc)?.close();
    const controller = new win.AbortController();
    const signalOpen = controller.signal;
    const dialog = trigger.closest("dialog");
    const element = doc.createElement("div");
    element.className = "ws-model-pop";
    const search = input ?? doc.createElement("input");
    if (!input) {
      search.className = "ws-model-search";
      search.type = "text";
      search.value = initial;
      search.autocomplete = "off";
      search.spellcheck = false;
      search.placeholder = tr("js.lmenu.model.search");
      search.setAttribute("aria-label", search.placeholder);
      search.setAttribute("role", "combobox");
      search.setAttribute("aria-autocomplete", "list");
      search.setAttribute("aria-expanded", "true");
      search.setAttribute("aria-controls", id);
      element.append(search);
    }
    const list = element.appendChild(doc.createElement("div"));
    list.className = "ws-model-list";
    list.id = id;
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", options.label);
    const patch = modelList(list, tr);
    let rows: ModelOption[] = [];
    let current: ModelOption | undefined;
    let index = -1;

    // A manual popover keeps a dialog descendant in its focus scope while
    // escaping its overflow clip and transformed entrance animation.
    (dialog ?? doc.body).append(element);
    if (dialog && typeof element.showPopover === "function") {
      element.popover = "manual";
      element.showPopover();
    }
    const layout = watchModelLayout(scheduler, trigger, anchor, element, list,
      options.minWidth ?? 320, signalOpen, () => close(false));

    function highlight(next: number, reveal = true) {
      index = next;
      const row = rows[next];
      if (current !== row) {
        current?.element.classList.remove("is-active");
        current = row;
        row?.element.classList.add("is-active");
        attribute(search, "aria-activedescendant", row?.element.id ?? null);
        if (!input) attribute(trigger, "aria-activedescendant", row?.element.id ?? null);
      }
      if (reveal && row) layout.reveal(row.element);
    }

    function render(choices: readonly ModelChoice[], reset: boolean) {
      const query = input && showAll ? "" : search.value;
      const result = patch(choices, query, trigger.value);
      rows = result.rows;
      const selected = rows.findIndex(row => row.value === trigger.value);
      let next = !reset && current ? rows.findIndex(row => row.value === current?.value) : -1;
      if (next < 0 && !input && rows.length) next = query.trim() ? 0 : Math.max(0, selected);
      const moved = index !== next;
      highlight(next, moved || result.changed);
      if (input && showAll && next < 0 && selected >= 0 && (reset || result.changed)) {
        layout.reveal(rows[selected]!.element);
      }
      if (result.changed) layout.schedule();
    }

    function keydown(event: KeyboardEvent) {
      if (event.isComposing || event.keyCode === 229) return;
      const key = event.key;
      // Let the browser commit typed IDs when no suggestion is highlighted.
      if (key === "Tab" || (key === "Enter" && input && !current)) {
        close(!input);
        return;
      }
      if (!["Escape", "Enter", "Home", "End", "ArrowUp", "ArrowDown"].includes(key)) return;
      event.preventDefault();
      event.stopPropagation();
      if (key === "Escape") close(true);
      else if (key === "Enter") {
        if (current) pick(current);
        else close(true);
      } else if (rows.length) {
        if (key === "Home") highlight(0);
        else if (key === "End") highlight(rows.length - 1);
        else if (key === "ArrowUp") highlight(index <= 0 ? rows.length - 1 : index - 1);
        else highlight((index + 1) % rows.length);
      }
    }

    function outside(event: Event) {
      const target = event.target;
      if (target instanceof win.Node && !element.contains(target) && !anchor.contains(target)
        && !trigger.contains(target) && !toggle?.contains(target)) close(false);
    }
    const listen = { signal: signalOpen };
    doc.addEventListener("pointerdown", outside, { ...listen, capture: true });
    doc.addEventListener("focusin", outside, { ...listen, capture: true });
    dialog?.addEventListener("close", () => close(false), listen);
    dialog?.addEventListener("cancel", event => {
      event.preventDefault();
      event.stopPropagation();
      close(true);
    }, listen);
    if (!input) {
      search.addEventListener("input", () => refresh(true), listen);
      search.addEventListener("keydown", keydown, listen);
    }
    element.addEventListener("mousedown", event => {
      if (event.target !== search) event.preventDefault();
    }, listen);
    list.addEventListener("click", event => {
      const node = event.target instanceof win.Element && event.target.closest('[role="option"]');
      const row = rows.find(item => item.element === node);
      if (!row) return;
      event.preventDefault();
      event.stopPropagation();
      pick(row);
    }, listen);
    popup = {
      trigger, element, refresh: render, keydown, close,
      dispose() {
        controller.abort();
        element.remove();
      },
    };
    active.set(doc, popup);
    expanded(true);
    refresh(true);
    if (signalOpen.aborted) return;
    options.onOpen?.(element);
    if (signalOpen.aborted) return;
    if (input) focusTrigger();
    else search.focus({ preventScroll: true });
  }

  trigger.setAttribute("role", "combobox");
  trigger.setAttribute("aria-haspopup", "listbox");
  expanded(false);
  if (input) {
    input.autocomplete = "off";
    input.spellcheck = false;
    input.setAttribute("aria-autocomplete", "list");
    if (!input.hasAttribute("aria-label")) input.setAttribute("aria-label", options.label);
    input.addEventListener("focus", () => open(true), { signal });
    input.addEventListener("click", () => { if (!popup) open(true); }, { signal });
    input.addEventListener("input", () => open(false), { signal });
  }
  const button = input ? toggle : trigger;
  button?.addEventListener("mousedown", event => { if (input) event.preventDefault(); }, { signal });
  button?.addEventListener("click", event => {
    event.preventDefault();
    event.stopPropagation();
    if (!close(true)) open(true);
  }, { signal });
  const control: HTMLElement = trigger;
  control.addEventListener("keydown", event => {
    if (event.isComposing || event.keyCode === 229 || disabled()) return;
    if (popup) {
      popup.keydown(event);
      return;
    }
    const key = event.key;
    if (key === "ArrowDown" || key === "ArrowUp" || (!input && (key === "Home" || key === "End"))) {
      event.preventDefault();
      event.stopPropagation();
      open(true);
      const opened = active.get(doc);
      if (opened?.trigger === trigger && (input || key === "Home" || key === "End")) opened.keydown(event);
    } else if (!input && key.length === 1 && key !== " " && !event.metaKey && !event.ctrlKey && !event.altKey) {
      event.preventDefault();
      event.stopPropagation();
      open(true, key);
    }
  }, { signal });
  refresh();
  return {
    open, close, refresh: () => refresh(),
    dispose() {
      lifetime.abort();
      close(false);
    },
  };
}
