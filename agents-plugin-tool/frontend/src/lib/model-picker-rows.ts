import type { ModelChoice } from "./model-picker-types.ts";

export function modelValue(choice: ModelChoice): string {
  return choice.value ?? choice.id;
}

function details(choice: ModelChoice): string {
  // A sparse catalog already has the ID on the first line.
  const id = choice.label && choice.label !== choice.id ? choice.id : "";
  return [id, choice.provider].filter(Boolean).join(" · ") || choice.harness;
}

export function modelRow(choice: ModelChoice, tr: (key: string) => string) {
  const primary = choice.label || choice.id || tr("js.sup.default");
  const secondary = choice.id ? details(choice) : tr("js.lmenu.model.harness_default");
  const badges: string[] = [];
  if (choice.thinking) badges.push(tr("js.settings.combo.thinking"));
  if (choice.available === false) badges.push(tr("js.settings.combo.unavailable"));
  if (choice.isDefault && primary !== tr("js.sup.default")) badges.push(tr("js.sup.default"));
  const title = [primary, secondary, ...badges].filter(Boolean).join(" · ");
  return { value: modelValue(choice), primary, secondary, title, badges };
}

// Preserve the hero's subsequence scoring, including word starts and runs.
// Offsets refer to the original string so highlighting never slices an emoji.
function fuzzy(text: string, query: string) {
  const indices: number[] = [];
  let offset = 0, next = 0, run = 0, score = 0;
  for (const character of text) {
    const lower = character.toLowerCase();
    if (query.startsWith(lower, next)) {
      run++;
      score += 1 + run * 2 + (offset === 0 || /[^a-z0-9]/i.test(text.charAt(offset - 1)) ? 3 : 0);
      for (let i = 0; i < character.length; i++) indices.push(offset + i);
      next += lower.length;
      if (next === query.length) return { score: score - text.length / 100, indices };
    } else {
      run = -1;
    }
    offset += character.length;
  }
  return null;
}

export interface ModelMatch {
  choice: ModelChoice;
  score: number;
  indices: number[];
  secondaryIndices: number[];
}

export function rankModels(choices: readonly ModelChoice[], query: string): ModelMatch[] {
  const q = query.toLowerCase().replace(/\s+/g, "");
  const matches: ModelMatch[] = [];
  for (const choice of choices) {
    if (!q) {
      matches.push({ choice, score: 0, indices: [], secondaryIndices: [] });
      continue;
    }
    const primary = fuzzy(choice.label || choice.id, q);
    const secondary = choice.id && (choice.provider || choice.label && choice.label !== choice.id)
      ? fuzzy(details(choice), q) : null;
    // Some adapters submit provider-prefixed IDs. Pasting one should also
    // find the row when the provider is displayed after the ID.
    const hit = primary || secondary || (choice.value && fuzzy(choice.value, q));
    if (hit) {
      matches.push({
        choice, score: hit.score + (primary ? 10 : 0),
        indices: primary?.indices ?? [], secondaryIndices: secondary?.indices ?? [],
      });
    }
  }
  return q ? matches.sort((a, b) => b.score - a.score) : matches;
}

function markedText(element: HTMLElement, text: string, indices: number[]) {
  if (!indices.length) {
    element.textContent = text;
    return;
  }
  let start = 0;
  for (let i = 0; i < indices.length; i++) {
    const offset = indices[i]!;
    if (offset > start) element.append(text.slice(start, offset));
    while (indices[i + 1] === indices[i]! + 1) i++;
    const mark = element.ownerDocument.createElement("mark");
    start = indices[i]! + 1;
    mark.textContent = text.slice(offset, start);
    element.append(mark);
  }
  if (start < text.length) element.append(text.slice(start));
}

export interface ModelOption {
  element: HTMLElement;
  choice: ModelChoice;
  value: string;
  snapshot: ModelChoice;
  query: string;
}

export function modelList(list: HTMLElement, tr: (key: string) => string) {
  const doc = list.ownerDocument;
  const empty = doc.createElement("div");
  empty.className = "ws-model-empty";
  empty.setAttribute("role", "status");
  empty.textContent = tr("js.lead.ns.nomatch");
  let previous = new Map<string, ModelOption>();
  let seq = 0;

  function option(match: ModelMatch, value: string, query: string) {
    const old = previous.get(value);
    const before = old?.snapshot;
    const { choice } = match;
    if (old && before && old.query === query &&
      before.id === choice.id && before.harness === choice.harness && before.provider === choice.provider &&
      before.label === choice.label && before.thinking === choice.thinking &&
      before.available === choice.available && before.isDefault === choice.isDefault) {
      old.choice = choice;
      return old;
    }
    const row = modelRow(choice, tr);
    const element = doc.createElement("div");
    element.className = "ws-model-option";
    element.id = list.id + "-" + ++seq;
    element.setAttribute("role", "option");
    element.dataset.modelId = match.choice.id;
    element.dataset.value = value;
    element.title = row.title;
    const heading = element.appendChild(doc.createElement("div"));
    heading.className = "ws-model-heading";
    const primary = heading.appendChild(doc.createElement("span"));
    primary.className = "ws-model-primary";
    markedText(primary, row.primary, match.indices);
    for (const text of row.badges) {
      const badge = heading.appendChild(doc.createElement("span"));
      badge.className = "ws-model-badge";
      badge.textContent = text;
    }
    const check = element.appendChild(doc.createElement("span"));
    check.className = "ws-model-check";
    check.setAttribute("aria-hidden", "true");
    check.textContent = "✓";
    const secondary = element.appendChild(doc.createElement("div"));
    secondary.className = "ws-model-secondary";
    markedText(secondary, row.secondary, match.secondaryIndices);
    return { element, choice, value, snapshot: { ...choice }, query };
  }

  return (choices: readonly ModelChoice[], query: string, value: string) => {
    const next = new Map<string, ModelOption>();
    for (const match of rankModels(choices, query)) {
      const key = modelValue(match.choice);
      if (!next.has(key)) next.set(key, option(match, key, query));
    }
    let changed = false;
    for (const [key, old] of previous) {
      if (next.get(key) !== old) {
        old.element.remove();
        changed = true;
      }
    }
    previous = next;
    if (next.size && empty.parentNode) empty.remove();
    if (!next.size && !empty.parentNode) list.append(empty);
    let cursor = list.firstChild;
    const rows = Array.from(next.values());
    for (const row of rows) {
      const selected = String(row.value === value);
      if (row.element.getAttribute("aria-selected") !== selected) row.element.setAttribute("aria-selected", selected);
      if (row.element !== cursor) {
        list.insertBefore(row.element, cursor);
        changed = true;
      } else cursor = cursor.nextSibling;
    }
    return { rows, changed };
  };
}
