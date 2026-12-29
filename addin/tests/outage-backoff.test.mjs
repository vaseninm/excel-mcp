import assert from "node:assert/strict";
import test from "node:test";
import { loadBridgeModule } from "./helpers/load-module.mjs";

const { OutageBackoff } = await loadBridgeModule("src/bridge/outage-backoff.ts");

test("a restarted service is noticed within 1.5 seconds during the first minute", () => {
  const backoff = new OutageBackoff(500, 15_000);
  assert.deepEqual(
    [backoff.next(), backoff.next(), backoff.next(), backoff.next()],
    [500, 1000, 1500, 1500],
  );
  let waited = 4500;
  while (waited < 60_000) {
    const delay = backoff.next();
    assert.equal(delay, 1500);
    waited += delay;
  }
  assert.deepEqual(
    [1, 2, 3, 4, 5].map(() => backoff.next()),
    [3000, 6000, 12_000, 15_000, 15_000],
  );
  backoff.reset();
  assert.equal(backoff.next(), 500);
});
