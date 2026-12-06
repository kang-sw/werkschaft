/** The display target already applies the live renderer's sRGB transfer.
 * WebGL stores premultiplied sRGB; ImageData needs straight sRGB. Divide once
 * (without a second gamma transfer) so translucent outlines have no dark fringe.
 * Flip WebGL's bottom-up rows while writing, with no intermediate pixel copy. */
export function readSrgbForeground(pixels: Uint8Array, out: Uint8ClampedArray, width: number, height: number) {
  const stride = width * 4;
  for (let y = 0; y < height; y++) {
    let dst = (height - y - 1) * stride;
    for (let src = y * stride; src < (y + 1) * stride; src += 4, dst += 4) {
      const a = pixels[src + 3]!;
      out[dst + 3] = a;
      for (let c = 0; c < 3; c++) out[dst + c] = a ? pixels[src + c]! * 255 / a : 0;
    }
  }
}
