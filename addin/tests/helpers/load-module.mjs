import assert from "node:assert/strict";
import { fileURLToPath } from "node:url";
import { build } from "vite";

const addinRoot = new URL("../../", import.meta.url);
const cache = new Map();

/**
 * Builds one TypeScript module with Vite and imports the result, so tests run
 * the same code the bundle ships rather than a re-implementation.
 */
export async function loadBridgeModule(entry) {
  const cached = cache.get(entry);
  if (cached) return cached;
  const loading = (async () => {
    const output = await build({
      root: fileURLToPath(addinRoot),
      logLevel: "silent",
      ssr: { noExternal: true },
      build: {
        write: false,
        ssr: fileURLToPath(new URL(entry, addinRoot)),
        rollupOptions: { output: { format: "es" } },
      },
    });
    const bundles = Array.isArray(output) ? output : [output];
    const chunk = bundles
      .flatMap((bundle) => bundle.output)
      .find((item) => item.type === "chunk" && item.isEntry);
    assert.ok(chunk, `Vite should emit an entry module for ${entry}`);
    return import(`data:text/javascript;base64,${Buffer.from(chunk.code).toString("base64")}`);
  })();
  cache.set(entry, loading);
  return loading;
}
