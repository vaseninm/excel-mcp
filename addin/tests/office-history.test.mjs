import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { createContext, runInContext } from "node:vm";
import { build } from "vite";

const root = fileURLToPath(new URL("../", import.meta.url));
const source = await readFile(new URL("../taskpane.html", import.meta.url), "utf8");

function historyScripts(html) {
  const scripts = [...html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/g)];
  const officeIndex = scripts.findIndex(([tag]) => tag.includes("/hosted/office.js"));
  assert.ok(officeIndex > 0, "history must be captured before Office.js");
  const before = scripts[officeIndex - 1];
  const after = scripts[officeIndex + 1];
  assert.ok(after, "history must be restored after Office.js");
  for (const script of [before, after]) {
    assert.ok(!/\bsrc=|\btype=|\basync\b|\bdefer\b/.test(script[1]));
    assert.match(script[2], /__excelLiveMcpHistory/);
  }
  assert.ok(!/\basync\b|\bdefer\b/.test(scripts[officeIndex][1]));
  return [before[2], after[2]];
}

function verifyNativeHistory(html, officeLoads = true) {
  const calls = [];
  const history = {
    replaceState(...args) {
      assert.equal(this, history, "native history method must retain its receiver");
      calls.push(["replace", ...args]);
    },
    pushState(...args) {
      assert.equal(this, history, "native history method must retain its receiver");
      calls.push(["push", ...args]);
    },
  };
  const replace = history.replaceState;
  const push = history.pushState;
  const window = { history };
  const context = createContext({ window });
  const [capture, restore] = historyScripts(html);
  runInContext(capture, context);
  assert.equal(window.__excelLiveMcpHistory.replaceState, replace);
  assert.equal(window.__excelLiveMcpHistory.pushState, push);
  if (officeLoads) {
    history.replaceState = null;
    history.pushState = null;
  }
  runInContext(restore, context);
  assert.equal(history.replaceState, replace);
  assert.equal(history.pushState, push);
  assert.ok(!Object.hasOwn(window, "__excelLiveMcpHistory"));
  history.replaceState(null, "", "/taskpane.html?host=excel");
  history.pushState(null, "", "/taskpane.html");
  assert.deepEqual(calls, [
    ["replace", null, "", "/taskpane.html?host=excel"],
    ["push", null, "", "/taskpane.html"],
  ]);
}

test("native history is restored after Office.js clears both methods, without cached globals", () => {
  verifyNativeHistory(source);
});

test("a failed Office.js load leaves the original history intact", () => {
  verifyNativeHistory(source, false);
});

test("missing native APIs remain unavailable rather than being replaced by fake success", () => {
  const window = { history: { replaceState: undefined, pushState: undefined } };
  const context = createContext({ window });
  const [capture, restore] = historyScripts(source);
  runInContext(capture, context);
  window.history.replaceState = null;
  window.history.pushState = null;
  runInContext(restore, context);
  assert.equal(window.history.replaceState, undefined);
  assert.equal(window.history.pushState, undefined);
  assert.ok(!Object.hasOwn(window, "__excelLiveMcpHistory"));
});

test("production and diagnostic builds preserve synchronous capture/Office.js/restore order", async () => {
  for (const flag of ["0", "1"]) {
    const result = await build({
      root,
      logLevel: "silent",
      define: {
        "import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_SETUP_PROBE": JSON.stringify(flag),
      },
      build: { write: false },
    });
    const html = result.output.find((entry) => entry.fileName === "taskpane.html");
    assert.ok(html);
    verifyNativeHistory(String(html.source));
  }
});
