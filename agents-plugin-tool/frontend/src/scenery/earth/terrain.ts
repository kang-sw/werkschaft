import { heightRange } from './check.ts';
import { services } from './tiles.ts';
import type { Samples } from './tiles.ts';

/** Turns a checked image into 512 x 512 RGBA pixels, without colour conversion. */
export type PixelDecoder = (bytes: Uint8Array, signal: AbortSignal) => Promise<Uint8Array>;

const side = 512;
const noData = -32768;

/**
 * Reads one height tile: metres = red * 256 + green + blue / 256 - 32768.
 * Black, which is the lowest value of that scale, and clear pixels are gaps
 * and become noData. Any height in range counts, also level ground and 0.
 */
export async function decodeHeights(bytes: Uint8Array, signal: AbortSignal, pixels: PixelDecoder = canvasPixels): Promise<Samples> {
  signal.throwIfAborted();
  checkImage(bytes);
  const rgba = await pixels(bytes, signal);
  signal.throwIfAborted();
  if (rgba.length !== side * side * 4) fail('pixels do not fill the tile');
  const samples = new Float32Array(side * side);
  for (let i = 0, at = 0; i < samples.length; i++, at += 4) {
    const alpha = rgba[at + 3]!, height = rgba[at]! * 256 + rgba[at + 1]! + rgba[at + 2]! / 256 + noData;
    if (alpha === 0 || (alpha === 255 && height === noData)) samples[i] = noData;
    else if (alpha === 255 && height >= heightRange.low && height <= heightRange.high) samples[i] = height;
    else fail(`sample ${i} is out of range`);
  }
  return { samples, width: side, height: side, noData };
}

/** A lossy image or another size would only show once decoded, as wrong heights. */
function checkImage(bytes: Uint8Array): void {
  if (bytes.length > services.limits.tileBytes) fail('too large');
  if (bytes.length < 26) fail('cut short or not an image');
  const data = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength), word = (at: number) => data.getUint32(at, true);
  if (word(0) !== 0x46464952 || word(8) !== 0x50424557) fail('not a WebP image'); // 'RIFF', 'WEBP'
  if (word(4) + 8 !== bytes.length) fail('length does not match');
  // 'VP8L'. The extended form can hold profiles and animation and is refused too.
  if (word(12) !== 0x4c385056) fail('not a plain lossless image');
  const length = word(16);
  if (20 + length + length % 2 !== bytes.length) fail('length does not match');
  // Signature, then width - 1 and height - 1 in 14 bits, an alpha hint, a version.
  const head = word(21);
  if (bytes[20] !== 0x2f || head >>> 29 !== 0) fail('not a plain lossless image');
  if ((head & 0x3fff) + 1 !== side || (head >>> 14 & 0x3fff) + 1 !== side) fail(`not ${side} x ${side} pixels`);
}

async function canvasPixels(bytes: Uint8Array, signal: AbortSignal): Promise<Uint8Array> {
  const image = await createImageBitmap(new Blob([bytes as Uint8Array<ArrayBuffer>], { type: 'image/webp' }), { colorSpaceConversion: 'none', premultiplyAlpha: 'none' });
  try {
    signal.throwIfAborted();
    if (image.width !== side || image.height !== side) fail(`not ${side} x ${side} pixels`);
    const context = new OffscreenCanvas(side, side).getContext('2d', { willReadFrequently: true });
    if (!context) fail('no canvas to read it');
    context.drawImage(image, 0, 0);
    return new Uint8Array(context.getImageData(0, 0, side, side).data.buffer);
  } finally {
    image.close();
  }
}

function fail(message: string): never {
  throw new Error(`height tile: ${message}`);
}
