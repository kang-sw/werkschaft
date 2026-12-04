import { bootstrapClassicViews } from "./bootstrap.ts";
import type { WsViewGlobal } from "./types.ts";

bootstrapClassicViews(window as unknown as WsViewGlobal, document);
