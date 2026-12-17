import { mount } from "./lib/rail-session-migrate.ts";

export { mount };

if (typeof document !== "undefined") {
  mount(document);
}
