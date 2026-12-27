import { createPlaceSearch } from './search.ts';
import type { PlaceCommand, PlaceReply } from './search.ts';
import { decodeShapes } from './shapes.ts';
import { decodeHeights } from './terrain.ts';
import { services } from './tiles.ts';
import type { Adapters } from './tiles.ts';
import { createPlaceTransport } from './transport.ts';

/** What the search needs of a worker. A worker from a blob has the origin of its page. */
export type PlaceWorkerScope = {
  readonly location: { readonly origin: string };
  postMessage(reply: PlaceReply, buffers: ArrayBuffer[]): void;
  addEventListener(type: 'message', listener: (event: { readonly data: PlaceCommand }) => void): void;
};

const serviceAdapters: Adapters = {
  shapes: decodeShapes,
  heights: (bytes, signal) => decodeHeights(bytes, signal),
  credits: { shapes: services.map.credit, heights: services.height.credit },
};

/** Serves the place search in a worker. Nothing is requested before the first command. */
export function servePlaceSearch(scope: PlaceWorkerScope, transport = createPlaceTransport(scope.location.origin), adapters = serviceAdapters): void {
  const receive = createPlaceSearch({ transport, adapters, post: (reply, buffers) => scope.postMessage(reply, buffers) });
  scope.addEventListener('message', ({ data }) => receive(data));
}
