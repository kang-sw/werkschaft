import decodeQR from "qr/decode.js";

const maxImagePixels = 16 * 1024 * 1024;

export function decodeQRFromRGBA(data: Uint8Array | Uint8ClampedArray, width: number, height: number): string | null {
  if (!Number.isSafeInteger(width) || !Number.isSafeInteger(height) || width < 1 || height < 1 || width * height > maxImagePixels || data.length !== width * height * 4) {
    throw new Error("Invalid or oversized QR image");
  }
  try {
    return decodeQR({ data, width, height });
  } catch {
    // No symbol, a partial camera frame, or a damaged QR are ordinary misses.
    return null;
  }
}

function decodeImage(source: CanvasImageSource, width: number, height: number): string | null {
  if (!width || !height || width * height > maxImagePixels) throw new Error("Invalid or oversized QR image");
  const canvas = document.createElement("canvas");
  canvas.width = width;
  canvas.height = height;
  const context = canvas.getContext("2d", { willReadFrequently: true });
  if (!context) throw new Error("QR image canvas is unavailable");
  context.fillStyle = "#ffffff";
  context.fillRect(0, 0, width, height);
  context.drawImage(source, 0, 0);
  return decodeQRFromRGBA(context.getImageData(0, 0, width, height).data, width, height);
}

export async function decodeQRFromImageBlob(blob: Blob): Promise<string | null> {
  if (typeof globalThis.createImageBitmap === "function") {
    const image = await createImageBitmap(blob);
    try {
      return decodeImage(image, image.width, image.height);
    } finally {
      image.close();
    }
  }
  const url = URL.createObjectURL(blob);
  const image = new Image();
  try {
    await new Promise<void>((resolve, reject) => {
      image.onload = () => resolve();
      image.onerror = () => reject(new Error("Unable to read QR image"));
      image.src = url;
    });
    return decodeImage(image, image.naturalWidth, image.naturalHeight);
  } finally {
    image.onload = null;
    image.onerror = null;
    URL.revokeObjectURL(url);
  }
}

export interface CameraQRScannerOptions {
  onError?: (error: unknown) => void;
  signal?: AbortSignal;
}

export async function startCameraQRScanner(video: HTMLVideoElement, onResult: (value: string) => void, options: CameraQRScannerOptions = {}): Promise<() => void> {
  if (options.signal?.aborted) throw new DOMException("QR scanning was cancelled", "AbortError");
  if (document.hidden) throw new Error("QR scanning requires a visible page");
  let stopped = false;
  let stream: MediaStream | undefined;
  let frameID: number | undefined;
  const canvas = document.createElement("canvas");
  const context = canvas.getContext("2d", { willReadFrequently: true });
  if (!context) throw new Error("QR camera canvas is unavailable");

  const stop = (): void => {
    if (stopped) return;
    stopped = true;
    if (frameID !== undefined) video.cancelVideoFrameCallback(frameID);
    frameID = undefined;
    video.removeEventListener("timeupdate", scan);
    video.removeEventListener("error", cameraError);
    document.removeEventListener("visibilitychange", visibilityChanged);
    options.signal?.removeEventListener("abort", stop);
    if (stream) {
      for (const track of stream.getTracks()) {
        track.removeEventListener("ended", cameraError);
        track.stop();
      }
      if (video.srcObject === stream) {
        video.pause();
        video.srcObject = null;
      }
    }
  };
  const fail = (error: unknown): void => {
    stop();
    options.onError?.(error);
  };
  const cameraError = (): void => fail(new Error("QR camera stopped"));
  const visibilityChanged = (): void => { if (document.hidden) stop(); };
  const requestFrame = (): void => {
    if (!stopped && typeof video.requestVideoFrameCallback === "function") {
      frameID = video.requestVideoFrameCallback(() => {
        frameID = undefined;
        scan();
        requestFrame();
      });
    }
  };
  function scan(): void {
    if (stopped || video.readyState < 2 || !video.videoWidth || !video.videoHeight) return;
    try {
      // Bound camera work independently of sensor resolution.
      const scale = Math.min(1, 1280 / Math.max(video.videoWidth, video.videoHeight));
      const width = Math.max(1, Math.floor(video.videoWidth * scale));
      const height = Math.max(1, Math.floor(video.videoHeight * scale));
      if (canvas.width !== width) canvas.width = width;
      if (canvas.height !== height) canvas.height = height;
      context!.drawImage(video, 0, 0, width, height);
      const result = decodeQRFromRGBA(context!.getImageData(0, 0, width, height).data, width, height);
      if (result !== null) {
        stop();
        onResult(result);
      }
    } catch (error) {
      fail(error);
    }
  }

  document.addEventListener("visibilitychange", visibilityChanged);
  options.signal?.addEventListener("abort", stop, { once: true });
  try {
    stream = await navigator.mediaDevices.getUserMedia({ audio: false, video: { facingMode: { ideal: "environment" } } });
    if (stopped) {
      for (const track of stream.getTracks()) track.stop();
      return stop;
    }
    video.srcObject = stream;
    video.muted = true;
    video.playsInline = true;
    video.addEventListener("error", cameraError);
    for (const track of stream.getTracks()) track.addEventListener("ended", cameraError);
    await video.play();
    if (!stopped) {
      if (typeof video.requestVideoFrameCallback === "function") requestFrame();
      else video.addEventListener("timeupdate", scan);
    }
    return stop;
  } catch (error) {
    stop();
    throw error;
  }
}
