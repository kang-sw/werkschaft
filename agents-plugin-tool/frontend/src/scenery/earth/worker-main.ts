// Worker entry of the place search, bundled as text by worker-source.ts.
import { servePlaceSearch } from './worker.ts';
import type { PlaceWorkerScope } from './worker.ts';

servePlaceSearch(globalThis as unknown as PlaceWorkerScope);
