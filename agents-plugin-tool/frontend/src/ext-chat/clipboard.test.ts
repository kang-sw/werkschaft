import { test } from 'node:test';
import assert from 'node:assert/strict';
import { copyText } from './clipboard.ts';

test('copyText confirms native success and falls back only after rejection, restoring focus and selections', async () => {
  class Input {
    value = ''; tabIndex = 0; style = { cssText: '' }; selectionStart = 2; selectionEnd = 4; selectionDirection = 'backward'; removed = false;
    setAttribute(): void {}
    select(): void { selected = this.value; }
    remove(): void { this.removed = true; }
    focus(): void { focused = this; }
    setSelectionRange(start: number, end: number, direction: string): void { restored = [start, end, direction]; }
  }
  let focused: Input | null = null, selected = '', restored: unknown[] = [], native = '', reject = false, result = true, throws = false;
  const focus = new Input(), areas: Input[] = [], range = { cloneRange: () => range }, saved: unknown[] = [];
  const selection = { rangeCount: 1, getRangeAt: () => range, removeAllRanges: () => { saved.length = 0; }, addRange: (r: unknown) => saved.push(r) };
  for (const [name, value] of Object.entries({
    HTMLInputElement: Input, HTMLTextAreaElement: Input,
    navigator: { clipboard: { writeText: async (text: string) => { if (reject) throw new Error('denied'); native = text; } } },
    document: { activeElement: focus, getSelection: () => selection, createElement: () => { const area = new Input(); areas.push(area); return area; }, body: { append() {} }, execCommand: (command: string) => { assert.equal(command, 'copy'); if (throws) throw new Error('denied'); return result; } },
  })) Object.defineProperty(globalThis, name, { value, configurable: true });
  assert.equal(await copyText('native'), true); assert.equal(native, 'native'); assert.equal(areas.length, 0);
  reject = true;
  for (const outcome of [true, false, 'throw'] as const) {
    result = outcome === true; throws = outcome === 'throw'; restored = [];
    assert.equal(await copyText('fallback'), result); assert.equal(selected, 'fallback');
    assert(areas.at(-1)!.removed); assert.equal(focused, focus); assert.deepEqual(restored, [2, 4, 'backward']); assert.deepEqual(saved, [range]);
  }
});
