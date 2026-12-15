import { installReporter } from "./reporter.ts";

try {
  if (typeof window !== "undefined") installReporter(window);
} catch { /* diagnostics must never prevent dashboard startup */ }
