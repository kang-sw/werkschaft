// Worker entry of a land light helper. The page bundles it as text through
// `worker-source:` and hands that to the worker that calls landLightWorkers():
// a worker cannot bundle another one itself.
import { serveLandLight } from './land-light-helper.ts';
import type { HelperScope } from './land-light-helper.ts';

serveLandLight(globalThis as unknown as HelperScope);
