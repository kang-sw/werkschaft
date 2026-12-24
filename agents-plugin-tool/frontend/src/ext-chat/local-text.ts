// Interface text that has no entry in the shared translation tables yet.
// Korean and English only; every other language reads the English text.
export function say(ko: string, en: string): string {
  const lang = (window as unknown as { wsI18n?: { lang?: string } }).wsI18n?.lang || '';
  return lang.toLowerCase().startsWith('ko') ? ko : en;
}
