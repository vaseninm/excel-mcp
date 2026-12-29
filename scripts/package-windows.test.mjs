import assert from "node:assert/strict";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import test from "node:test";

import { readOptions, verifyWindowsBinary, versionSource } from "./package-windows.mjs";
import { workspaceRoot } from "./workspace.mjs";

const read = (...parts) => readFileSync(join(workspaceRoot, ...parts), "utf8");

test("packaging options are explicit", () => {
  assert.deepEqual(readOptions([]), { version: "0.0.0", programsOnly: false });
  assert.deepEqual(readOptions(["--version", "1.2.3", "--programs-only"]), { version: "1.2.3", programsOnly: true });
  for (const refused of [["--version"], ["--version", "1.2"], ["--version", '1.2.3"'], ["x"]]) assert.throws(() => readOptions(refused));
  assert.match(versionSource("1.2.3"), /AssemblyFileVersion\("1\.2\.3\.0"\)/);
});

test("a binary is checked for processor and console mode", () => {
  const bytes = Buffer.alloc(256);
  bytes.write("MZ", 0, "latin1");
  bytes.writeUInt32LE(64, 60);
  bytes.write("PE\0\0", 64, "latin1");
  bytes.writeUInt16LE(0x8664, 68);
  bytes.writeUInt16LE(2, 64 + 24 + 68);
  assert.doesNotThrow(() => verifyWindowsBinary(bytes, 2));
  assert.throws(() => verifyWindowsBinary(bytes, 3));
  bytes.writeUInt16LE(0x14c, 68);
  assert.throws(() => verifyWindowsBinary(bytes, 2));
  assert.throws(() => verifyWindowsBinary(Buffer.from("MZ"), 2));
});

test("the setup window has words for every code, step and assistant", () => {
  const folder = join(workspaceRoot, "internal", "winsetup");
  const go = readdirSync(folder).filter((name) => name.endsWith(".go") && !name.endsWith("_test.go")).map((name) => read("internal", "winsetup", name)).join("\n");
  const texts = read("native", "windows", "wizard", "Texts.cs");
  const group = (name) => new Set([...texts.match(new RegExp(`${name} = new Dictionary<string, string>\\s*\\{([\\s\\S]*?)\\};`))[1].matchAll(/\{ "([^"]+)",/g)].map((match) => match[1]));
  const codes = new Set([...go.matchAll(/"([A-Z]+(?:_[A-Z]+)+|BUSY|UNKNOWN)"/g)].map((match) => match[1]).filter((code) => !["CODEX_HOME", "CLAUDE_CONFIG_DIR"].includes(code)));
  assert.ok(codes.size > 30);
  assert.deepEqual([...group("Problems")].sort(), [...codes].sort());
  const steps = new Set([...go.matchAll(/engine\.step\("([a-z]+)"\)/g)].map((match) => match[1]));
  assert.deepEqual([...group("Steps")].sort(), [...steps].sort());
  const clients = [...read("internal", "setup", "models.go").matchAll(/Client\w+\s+Client = "([^"]+)"/g)].map((match) => match[1]);
  assert.deepEqual([...group("Names")].sort(), clients.sort());
});

test("window, installer and engine agree on names", () => {
  const installer = read("native", "windows", "installer", "excel-mcp.iss");
  const names = read("internal", "setup", "windows_names.go");
  for (const name of ["excel-live-mcp.exe", "excel-live-mcp-service.exe"]) {
    assert.ok(installer.includes(name) && names.includes(`"${name}"`));
  }
  const command = read("internal", "winsetup", "command.go");
  for (const action of ["stop", "uninstall", "uninstall-keep-entries"]) {
    assert.ok(installer.includes(`Engine('${action}'`) && command.includes(`"${action}"`));
  }
  assert.match(installer, /if Code = 3 then/);
  assert.match(command, /ExitEntriesLeft = 3/);
  assert.ok(read("native", "windows", "wizard", "Program.cs").includes("ExcelMCPWindow") && installer.includes("AppMutex=Local\\ExcelMCPWindow"));
});

test("the window keeps to the C# that the compiler inside Windows accepts", () => {
  const folder = join(workspaceRoot, "native", "windows", "wizard");
  for (const name of readdirSync(folder).filter((file) => file.endsWith(".cs"))) {
    const source = read("native", "windows", "wizard", name).replace(/\/\/.*$/gm, "").replace(/@?"(?:[^"\\]|\\.)*"/g, '""');
    assert.doesNotMatch(source, /\$"|\?\.|\?\[|\bnameof\(|\bout var\b|\bis \w+ \w+\)|\bnew\(\)|\busing static\b/, name);
    assert.doesNotMatch(source, /\)\s*=>\s*[^;{]*;\s*$(?<!=.*=>.*)/m, name);
    for (const [open, close] of ["{}", "()", "[]"]) assert.equal(source.split(open).length, source.split(close).length, `${name}: ${open}${close}`);
  }
});
