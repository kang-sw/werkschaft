import test from "node:test";
import assert from "node:assert/strict";
import { compactTokens, parseAgentUsage, usageLine, usageUsd } from "./agent-usage-line.ts";
import type { AgentUsage } from "./agent-usage-line.ts";

const t = (key: string, ...args: (string | number)[]) => (args.length ? key + "(" + args.join(",") + ")" : key);
const usage = (over: Partial<AgentUsage> = {}): AgentUsage =>
  ({ input: 12300, output: 4100, cacheRead: 35000, cacheWrite: 5000, cacheHitPct: 71.2, usd: 0.42, priced: true, ...over });

test("compactTokens follows the telemetry matrix rounding", () => {
  assert.deepEqual([0, 999, 1000, 12345, 123456, 999499, 1_234_567].map(compactTokens), ["0", "999", "1K", "12.3K", "123K", "999K", "1.2M"]);
});

test("usd: priced is exact, partial gets +, nothing priced is a dash and never $0.00", () => {
  assert.equal(usageUsd(usage()), "~$0.42");
  assert.equal(usageUsd(usage({ priced: false })), "~$0.42+");
  assert.equal(usageUsd(usage({ usd: 0, priced: false })), "—");
  assert.equal(usageUsd(usage({ usd: 0.004 })), "<$0.01");
  assert.equal(usageUsd(usage({ input: 0, output: 0, cacheRead: 0, cacheWrite: 0, usd: 0 })), "—");
});

test("usageLine: present, absent and empty-cache shapes", () => {
  assert.deepEqual(usageLine(usage(), t), { tokens: "\u2191 12.3K / \u2193 4.1K", cache: "js.agentusage.cache(71)", usd: "~$0.42",
    title: "js.agentusage.title(12,300,4,100,35,000,5,000)" });
  const partial = usageLine(usage({ priced: false }), t);
  assert.match(partial.title, /js\.agentusage\.partial$/);
  const absent = usageLine(null, t);
  assert.deepEqual([absent.tokens, absent.cache, absent.usd], ["\u2191 \u2014 / \u2193 \u2014", "js.agentusage.cache_none", "\u2014"]);
  assert.equal(usageLine(usage({ input: 0, cacheRead: 0, cacheWrite: 0, cacheHitPct: 0 }), t).cache, "js.agentusage.cache_none");
});

test("parseAgentUsage rejects non-objects and coerces malformed fields", () => {
  assert.equal(parseAgentUsage(null), null);
  assert.equal(parseAgentUsage([1]), null);
  assert.deepEqual(parseAgentUsage({ input: 5, output: "x", priced: "yes" }),
    { input: 5, output: 0, cacheRead: 0, cacheWrite: 0, cacheHitPct: 0, usd: 0, priced: false });
});
