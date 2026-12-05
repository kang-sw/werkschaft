// Classic-script entry (IIFE, window.WsVoiceChunker) for the dashboard's
// classic voice fragments. The AudioWorklet processor ships inline as a string
// and is loaded through a blob: URL, so no generated-asset HTTP route exists.

import WORKLET_SOURCE from "worker-source:./worklet-processor.ts";
import { createChunkedExternalSession as createSession } from "./session.ts";
import { createMeetingSession as createMeeting } from "./meeting.ts";
import type { MeetingSession, MeetingSessionOptions } from "./meeting.ts";
import type { ChunkedExternalSession, ChunkedSessionOptions } from "./session.ts";

export { encodeWavPCM16 } from "./wav.ts";
export {
  DEFAULT_SILENCE_THRESHOLD_MS,
  MAX_SILENCE_THRESHOLD_MS,
  MIN_SILENCE_THRESHOLD_MS,
  clampSilenceThresholdMs,
  createSilenceSegmenter,
} from "./segmenter.ts";
export { MAX_PENDING_BYTES, MAX_PENDING_CHUNKS, composeTranscript, createUploadQueue, isQueueCancelledError } from "./queue.ts";
export { isCaptureCancelledError, startPcmCapture } from "./capture.ts";
export { WORKLET_SOURCE };

export type ClassicSessionOptions = Omit<ChunkedSessionOptions, "workletSource"> & { workletSource?: string };

export function createChunkedExternalSession(opts: ClassicSessionOptions): ChunkedExternalSession {
  return createSession({ ...opts, workletSource: opts.workletSource ?? WORKLET_SOURCE });
}

export type ClassicMeetingOptions = Omit<MeetingSessionOptions, "workletSource"> & { workletSource?: string };

export function createMeetingSession(opts: ClassicMeetingOptions): MeetingSession {
  return createMeeting({ ...opts, workletSource: opts.workletSource ?? WORKLET_SOURCE });
}
