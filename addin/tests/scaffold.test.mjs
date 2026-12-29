import assert from "node:assert/strict";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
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
  assert.equal(url.search, "");
  assert.equal(url.hash, "");
  assert.equal(url.username, "");
  assert.equal(url.password, "");
  assert.ok(await read(url.pathname.slice(1)));
});

test("manifest and panel share Excel MCP branding with local high-DPI icons", async () => {
  const manifest = await read("manifest.xml");
  const html = await read("taskpane.html");
  assert.match(manifest, /<DisplayName DefaultValue="Excel MCP"\s*\/>/);
  assert.match(html, /<title>Excel MCP<\/title>/);
  assert.match(html, /<h1 id="title">[\s\S]*?Excel MCP<\/h1>/);
  assert.doesNotMatch(html, /Excel Live MCP/);
  assert.ok(html.indexOf("data-excel-bootstrap") < html.indexOf('rel="icon"'));
  assert.match(html, /class="brand-icon"[^>]*width="28" height="28" alt=""/);
  for (const [tag, size] of [
    ["IconUrl", 32],
    ["HighResolutionIconUrl", 64],
  ]) {
    const path = `/assets/icons/excel-mcp-${size}.png`;
    assert.ok(manifest.includes(`<${tag} DefaultValue="https://localhost:3000${path}"`));
    assert.ok(html.includes(path));
    const image = await readFile(new URL(`public${path}`, root));
    assert.deepEqual([...image.subarray(0, 8)], [137, 80, 78, 71, 13, 10, 26, 10]);
    assert.equal(image.toString("ascii", 12, 16), "IHDR");
    assert.equal(image.readUInt32BE(16), size);
    assert.equal(image.readUInt32BE(20), size);
  }
});

test("taskpane offers pairing and publishes only the recovery-gated mutation slice", async () => {
  const html = await read("taskpane.html");
  assert.match(html, /id="pairing-status" role="status">Не подключено/);
  assert.match(html, /ничего не читает и не изменяет автоматически/);
  assert.match(html, /id="relay-status" role="status"/);
  assert.match(html, /https:\/\/appsforoffice.microsoft.com\/lib\/1\/hosted\/office.js/);

  // Managed controls contain no credential inputs. The explicit advanced
  // owner's field must never be a plain-text or autofilled input.
  const inputs = [...html.matchAll(/<input\b[^>]*>/g)].map(([tag]) => tag);
  assert.equal(inputs.length, 1);
  assert.match(inputs[0], /type="password"/);
  assert.match(inputs[0], /autocomplete="off"/);
  assert.doesNotMatch(html, /\bvalue="pair-v1/);
  assert.match(html, /<form\b[^>]*id="pairing-form"[^>]*autocomplete="off"/);
  const buttons = [...html.matchAll(/<button\b[^>]*>/g)];
  assert.equal(buttons.length, 14);
  assert.match(html, /id="pane-hide"[^>]*hidden>/);
  assert.match(html, /id="managed-actions" hidden/);
  assert.match(html, /id="managed-forget-confirm" hidden/);
  assert.match(html, /<details id="advanced-pairing">/);
  assert.match(html, /<code>pairing show<\/code>/);

  // The form never posts anywhere: the credential is applied client-side.
  assert.doesNotMatch(html, /<form\b[^>]*\baction=/);

  const entry = html.match(/type="module" src="([^"]+)"/)?.[1];
  assert.ok(entry);
  const main = await read(entry.slice(1));
  assert.match(main, /import "\.\/taskpane.css"/);
  assert.match(main, /PairingController/);
  assert.match(main, /ManagedPairingController/);
  assert.match(main, /AddinTransport/);
  assert.match(main, /createReadHandlers/);
  assert.match(main, /createModifyObjectHandler/);
  assert.match(main, /createOfficeObjectAdapters/);
  assert.match(main, /createModifySheetHandler/);
  assert.match(main, /createModifyStructureHandler/);
  assert.match(main, /createRecalculateHandler/);
  assert.match(main, /createSetRangeHandler/);
  assert.match(main, /createRestoreOperationHandler/);
  assert.match(main, /HostVerifiedSetRangeRestorer/);
  assert.match(
    main,
    /VITE_EXCEL_LIVE_MCP_INTEGRATION_COPY_RANGE === "1"[\s\S]*createCopyRangeIntegrationHandler/,
  );
  assert.match(
    main,
    /VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS === "1"[\s\S]*createOfficeJsScriptHandler/,
  );

  const packageJson = JSON.parse(await read("package.json"));
  assert.deepEqual(packageJson.dependencies, {
    acorn: "8.18.0",
    ajv: "8.17.1",
    "ajv-formats": "3.0.1",
  });
});

test("no pairing credential is baked into the sources or the production bundle", async () => {
  // A real credential is `pair-v1.` plus 43 base64url characters. Nothing that
  // shape may appear in a shipped artifact or in a tracked source file.
  const credentialPattern = /(?:pair|addin|invite)-v1\.[A-Za-z0-9_-]{43}/;

  for (const path of [
    "manifest.xml",
    "taskpane.html",
    "src/taskpane/main.ts",
    "src/taskpane/pairing-controller.ts",
    "src/taskpane/managed-pairing-controller.ts",
    "src/bridge/pairing.ts",
    "src/bridge/managed-pairing.ts",
    "src/bridge/bootstrap-client.ts",
    "src/bridge/relay-client.ts",
    "src/bridge/transport.ts",
    "vite.config.ts",
  ]) {
    assert.doesNotMatch(
      await read(path),
      credentialPattern,
      `credential-shaped literal in ${path}`,
    );
  }

  const result = await build({
    root: fileURLToPath(root),
    logLevel: "silent",
    build: { write: false },
  });
  assert.ok("output" in result);
  for (const entry of result.output) {
    const source = entry.type === "chunk" ? entry.code : String(entry.source);
    assert.doesNotMatch(
      source,
      credentialPattern,
      `credential-shaped literal in ${entry.fileName}`,
    );
    // Vite inlines `import.meta.env` at build time; a secret must never be
    // reachable that way.
    assert.doesNotMatch(source, /PAIRING_SECRET/i, `pairing env reference in ${entry.fileName}`);
  }
});

test("clean build excludes all diagnostic flags and ignores credential environment canaries", async (t) => {
  // These are synthetic canaries, not installed profiles or live secrets.
  const canaries = [
    `pair-v1.${"A".repeat(43)}`,
    `addin-v1.${"E".repeat(43)}`,
    `invite-v1.${"I".repeat(43)}`,
  ];
  const definitions = Object.fromEntries(
    ["COPY_RANGE", "OFFICEJS", "OFFICEJS_SYNC_PROBE", "SETUP_PROBE"].map((flag) => [
      `import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_${flag}`,
      JSON.stringify("0"),
    ]),
  );
  for (const [index, name] of [
    "PAIRING_SECRET",
    "ADDIN_CREDENTIAL",
    "BOOTSTRAP_INVITATION",
  ].entries()) {
    const key = `VITE_${name}`;
    const previous = process.env[key];
    process.env[key] = canaries[index];
    t.after(() => {
      if (previous === undefined) delete process.env[key];
      else process.env[key] = previous;
    });
  }
  const result = await build({
    root: fileURLToPath(root),
    logLevel: "silent",
    define: definitions,
    build: { write: false },
  });
  assert.ok("output" in result);
  for (const entry of result.output) {
    const source = entry.type === "chunk" ? entry.code : String(entry.source);
    assert.ok(
      canaries.every((value) => !source.includes(value)),
      `environment canary in ${entry.fileName}`,
    );
    assert.doesNotMatch(source, /(?:pair|addin|invite)-v1\.[A-Za-z0-9_-]{43}/);
    assert.doesNotMatch(source, /copy_range requires an operation id/);
    assert.doesNotMatch(source, /Executed the confirmed restricted Office\.js script/);
    assert.doesNotMatch(source, /excel-live-mcp-test-final-sync-delay/);
    assert.doesNotMatch(source, /excel-live-mcp-setup-probe-v1|setup-probe-report/);
    assert.doesNotMatch(source, /VITE_(?:PAIRING_SECRET|ADDIN_CREDENTIAL|BOOTSTRAP_INVITATION)/);
  }
  const taskpane = result.output.find((entry) => entry.fileName === "taskpane.html");
  assert.equal(taskpane?.type, "asset");
  const html = String(taskpane.source);
  assert.ok(html.indexOf("data-excel-bootstrap") < html.indexOf("appsforoffice.microsoft.com"));
  assert.match(html, /window\.history\.replaceState/);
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

test("production build emits taskpane and resolves every local asset reference", async (t) => {
  const directory = await mkdtemp(join(tmpdir(), "excel-mcp-assets-"));
  t.after(() => rm(directory, { recursive: true, force: true }));
  const result = await build({
    root: fileURLToPath(root),
    logLevel: "silent",
    build: { outDir: directory },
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
    // Public PNGs are copied to disk by Vite, not included in Rollup's output.
    // Check actual production files for every local reference, including JS/CSS.
    assert.ok(!asset.split("/").includes(".."));
    assert.ok((await readFile(join(directory, asset))).length > 0, `Missing built asset: ${asset}`);
  }
  assert.match(html, /Не подключено/);

  const productionSource = result.output
    .map((entry) => (entry.type === "chunk" ? entry.code : String(entry.source)))
    .join("\n");
  assert.doesNotMatch(
    productionSource,
    /copy_range requires an operation id/,
    "normal production build must not register the integration-only copy handler",
  );
  assert.doesNotMatch(
    productionSource,
    /Executed the confirmed restricted Office\.js script/,
    "normal production build must not contain the integration-only script handler",
  );
  assert.doesNotMatch(
    productionSource,
    /excel-live-mcp-test-final-sync-delay/,
    "normal production build must not contain the Mac sync probe",
  );

  const integrationResult = await build({
    root: fileURLToPath(root),
    logLevel: "silent",
    define: {
      "import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_COPY_RANGE": JSON.stringify("1"),
    },
    build: { write: false },
  });
  assert.ok("output" in integrationResult);
  const integrationSource = integrationResult.output
    .map((entry) => (entry.type === "chunk" ? entry.code : String(entry.source)))
    .join("\n");
  assert.match(
    integrationSource,
    /copy_range requires an operation id/,
    "integration build must register the native copy handler",
  );

  const officeJsIntegrationResult = await build({
    root: fileURLToPath(root),
    logLevel: "silent",
    define: {
      "import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS": JSON.stringify("1"),
    },
    build: { write: false },
  });
  assert.ok("output" in officeJsIntegrationResult);
  const officeJsIntegrationSource = officeJsIntegrationResult.output
    .map((entry) => (entry.type === "chunk" ? entry.code : String(entry.source)))
    .join("\n");
  assert.match(
    officeJsIntegrationSource,
    /Executed the confirmed restricted Office\.js script/,
    "Office.js integration build must register only the restricted script handler",
  );
  assert.doesNotMatch(
    officeJsIntegrationSource,
    /excel-live-mcp-test-final-sync-delay/,
    "ordinary Office.js integration must not contain the Mac sync probe",
  );

  const syncProbeResult = await build({
    root: fileURLToPath(root),
    logLevel: "silent",
    define: {
      "import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS": JSON.stringify("1"),
      "import.meta.env.VITE_EXCEL_LIVE_MCP_INTEGRATION_OFFICEJS_SYNC_PROBE": JSON.stringify("1"),
    },
    build: { write: false },
  });
  assert.ok("output" in syncProbeResult);
  const syncProbeSource = syncProbeResult.output
    .map((entry) => (entry.type === "chunk" ? entry.code : String(entry.source)))
    .join("\n");
  assert.match(syncProbeSource, /excel-live-mcp-test-final-sync-delay/);
});
