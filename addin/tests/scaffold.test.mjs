import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import test from "node:test";
import { fileURLToPath } from "node:url";
import { build, resolveConfig } from "vite";

const root = new URL("../", import.meta.url);
const read = (path) => readFile(new URL(path, root), "utf8");

test("manifest identifies a Workbook taskpane with the actual HTTPS entry", async () => {
  const manifest = await read("manifest.xml");
  assert.match(manifest, /xsi:type="TaskPaneApp"/);
  assert.match(manifest, /<Host Name="Workbook"\s*\/>/);
  assert.match(manifest, /<Permissions>ReadWriteDocument<\/Permissions>/);
  const id = manifest.match(/<Id>([^<]+)<\/Id>/)?.[1];
  assert.match(id ?? "", /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/);
  assert.notEqual(id, "a4fe6143-6d9a-4980-8019-7f77ee713866");
  const source = manifest.match(/<SourceLocation DefaultValue="([^"]+)"/)?.[1];
  assert.ok(source);
  const url = new URL(source);
  assert.equal(url.origin, "https://localhost:3000");
  assert.equal(url.pathname, "/taskpane.html");
  assert.ok(await read(url.pathname.slice(1)));
});

test("taskpane exposes its real scaffold state without controls or runtime providers", async () => {
  const html = await read("taskpane.html");
  assert.match(html, /role="status">Не подключено/);
  assert.match(html, /не читает и не изменяет книгу/);
  assert.match(html, /https:\/\/appsforoffice.microsoft.com\/lib\/1\/hosted\/office.js/);
  assert.doesNotMatch(html, /<(button|input|form)\b/);
  const entry = html.match(/type="module" src="([^"]+)"/)?.[1];
  assert.ok(entry);
  assert.match(await read(entry.slice(1)), /import "\.\/taskpane.css"/);
  const packageJson = JSON.parse(await read("package.json"));
  assert.deepEqual(packageJson.dependencies, {
    ajv: "8.17.1",
    "ajv-formats": "3.0.1",
  });
});

test("browser-only dev and preview stay on loopback with no proxy or cert side effects", async () => {
  const config = await resolveConfig({ root: fileURLToPath(root) }, "serve");
  assert.equal(config.server.host, "127.0.0.1");
  assert.equal(config.preview.host, "127.0.0.1");
  assert.equal(config.server.strictPort, true);
  assert.equal(config.preview.strictPort, true);
  assert.equal(config.server.https, undefined);
  assert.equal(config.server.proxy, undefined);
});

test("production build emits taskpane and resolves every local asset reference", async () => {
  const result = await build({
    root: fileURLToPath(root),
    logLevel: "silent",
    build: { write: false },
  });
  assert.ok("output" in result);
  const output = new Map(result.output.map((entry) => [entry.fileName, entry]));
  const taskpane = output.get("taskpane.html");
  assert.equal(taskpane?.type, "asset");
  const html = String(taskpane.source);
  const localAssets = [...html.matchAll(/(?:src|href)="\.\/([^"]+)"/g)];
  assert.ok(localAssets.length >= 1);
  assert.ok([...output.keys()].some((name) => name.endsWith(".css")));
  for (const [, asset] of localAssets) {
    assert.ok(output.has(asset), `Missing emitted asset: ${asset}`);
  }
  assert.match(html, /Не подключено/);
});
