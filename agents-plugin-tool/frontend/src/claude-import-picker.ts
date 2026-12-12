import { mount } from "./lib/claude-import-picker.ts";

export { mount };

if (typeof document !== "undefined") {
  mount(document);
}
