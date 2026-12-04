// Mono 16-bit signed PCM RIFF/WAVE encoding for one sealed voice chunk. The
// header layout matches the single-shot encoder in dashboard-voice.js, so the
// transcribe endpoint sees byte-identical framing from both capture paths.

const HEADER_BYTES = 44;

function writeAscii(view: DataView, offset: number, text: string): void {
  for (let i = 0; i < text.length; i++) view.setUint8(offset + i, text.charCodeAt(i));
}

// encodeWavPCM16 concatenates chunks into one in-memory WAV blob; samples are
// clamped to [-1, 1] before quantization and nothing touches the disk.
export function encodeWavPCM16(chunks: readonly Float32Array[], sampleRate: number): Blob {
  const rate = sampleRate || 16000;
  let total = 0;
  for (const chunk of chunks) total += chunk.length;
  const buffer = new ArrayBuffer(HEADER_BYTES + total * 2);
  const view = new DataView(buffer);
  writeAscii(view, 0, "RIFF");
  view.setUint32(4, 36 + total * 2, true);
  writeAscii(view, 8, "WAVE");
  writeAscii(view, 12, "fmt ");
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, rate, true);
  view.setUint32(28, rate * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  writeAscii(view, 36, "data");
  view.setUint32(40, total * 2, true);
  let offset = HEADER_BYTES;
  for (const chunk of chunks) {
    for (let j = 0; j < chunk.length; j++) {
      const sample = Math.max(-1, Math.min(1, chunk[j] ?? 0));
      view.setInt16(offset, sample < 0 ? sample * 0x8000 : sample * 0x7fff, true);
      offset += 2;
    }
  }
  return new Blob([buffer], { type: "audio/wav" });
}
