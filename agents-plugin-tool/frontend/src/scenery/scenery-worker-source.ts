/// <reference path="../lib/companion-state-machine/worker-source.d.ts" />
// Bundled text of the scenery worker entry (build.mjs `worker-source:` plugin:
// a classic IIFE string started from a blob: URL). scenery-mount.ts imports
// this module dynamically so the build-only specifier never reaches Node tests
// (the reference keeps the specifier typed under the test tsconfig too).
import SCENERY_WORKER_SOURCE from 'worker-source:./scenery-worker-main.ts';

export default SCENERY_WORKER_SOURCE;
