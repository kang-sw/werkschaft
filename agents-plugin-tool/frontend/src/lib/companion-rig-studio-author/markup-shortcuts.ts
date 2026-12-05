/** Browser-owned chords remain available while frozen editor shortcuts are isolated. */
export function markupOwnsKey(event: Pick<KeyboardEvent, "key" | "ctrlKey" | "metaKey" | "altKey" | "shiftKey">, tag = "") {
  if (/^(INPUT|TEXTAREA|SELECT)$/.test(tag)) return false;
  const key = event.key.toLowerCase();
  if (key === "f12") return false;
  if ((event.ctrlKey || event.metaKey) && ["c", "x", "v", "a", "r", "f", "p", "t", "n", "w", "l", "tab", "+", "-", "="].includes(key)) return false;
  if ((event.ctrlKey || event.metaKey) && (event.shiftKey || event.altKey) && ["j", "i", "c"].includes(key)) return false;
  if (event.altKey && ["arrowleft", "arrowright", "f4"].includes(key)) return false;
  return true;
}
