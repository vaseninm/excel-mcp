import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, readFileSync, writeFileSync, symlinkSync, rmSync, existsSync, realpathSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { macTargets, localInfoPlist, freshOutput, verifyMacBinary, verifyMacIcon, productionAssetCheck, bundleChecksums } from "./package-macos.mjs";

function fixture(t) {
  const directory = mkdtempSync(join(realpathSync(tmpdir()), "excel-mcp-package-fixture-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  return directory;
}
function macho(arch, minimum = 0x000d0000) {
  const bytes = Buffer.alloc(80);
  bytes.writeUInt32LE(0xfeedfacf, 0); bytes.writeUInt32LE(macTargets.find((item) => item.arch === arch).cpu, 4);
  bytes.writeUInt32LE(2, 16); bytes.writeUInt32LE(48, 20);
  bytes.writeUInt32LE(0x32, 32); bytes.writeUInt32LE(24, 36); bytes.writeUInt32LE(1, 40); bytes.writeUInt32LE(minimum, 44);
  bytes.writeUInt32LE(0x1b, 56); bytes.writeUInt32LE(24, 60);
  Buffer.from("0123456789ab3def8123456789abcdef", "hex").copy(bytes, 64);
  return bytes;
}
test("Info.plist binds native executables, deployment and local-test status", () => {
  const info = localInfoPlist();
  assert.match(info, /CFBundleExecutable<\/key><string>ExcelMCP/);
  assert.match(info, /CFBundleIconFile<\/key><string>ExcelMCP\.icns/);
  assert.match(info, /ExcelMCPLocalTest<\/key><true/);
  assert.match(info, /LSMinimumSystemVersion<\/key><string>13\.0/);
  for (const value of ["../app", "1.2.3<key>", "1.2", "1.2.3-beta"]) assert.throws(() => localInfoPlist(value));
});
test("selected application icon contains native high-resolution resources and rejects malformed containers", () => {
  const bytes = readFileSync(new URL("../native/macos/assets/ExcelMCP.icns", import.meta.url));
  verifyMacIcon(bytes);
  assert.throws(() => verifyMacIcon(bytes.subarray(0, bytes.length - 1)));
  const wrongLength = Buffer.from(bytes); wrongLength.writeUInt32BE(7, 12);
  assert.throws(() => verifyMacIcon(wrongLength));
  const missing = Buffer.from(bytes); missing.write("xxxx", missing.indexOf(Buffer.from("ic10")), "ascii");
  assert.throws(() => verifyMacIcon(missing), /high-resolution/);
});
test("fresh output never overwrites or traverses a symlink", (t) => {
  const directory = fixture(t);
  const output = join(directory, "new");
  assert.equal(freshOutput(output), output);
  writeFileSync(join(output, "keep"), "keep");
  assert.throws(() => freshOutput(output));
  assert(existsSync(join(output, "keep")));
  symlinkSync(output, join(directory, "alias"));
  assert.throws(() => freshOutput(join(directory, "alias", "child")));
  assert.throws(() => freshOutput("relative-output"));
  assert(!existsSync(join(output, "child")));
});
test("thin Mach-O payloads must match the CPU and declared minimum", () => {
  for (const target of macTargets) assert.deepEqual(verifyMacBinary(macho(target.arch), target.arch), {
    architecture: target.arch, minimum_macos: "13.0.0", build_uuid: "01234567-89ab-3def-8123-456789abcdef",
  });
  assert.throws(() => verifyMacBinary(macho("amd64"), "arm64"));
  assert.throws(() => verifyMacBinary(macho("arm64", 0x000e0000), "arm64"));
  assert.throws(() => verifyMacBinary(Buffer.from("#!/bin/sh"), "arm64"));
  const oversized = macho("arm64"); oversized.writeUInt32LE(10000, 20);
  assert.throws(() => verifyMacBinary(oversized, "arm64"));
  const wrongPlatform = macho("arm64"); wrongPlatform.writeUInt32LE(2, 40);
  assert.throws(() => verifyMacBinary(wrongPlatform, "arm64"));
});
test("every architecture requires one well-formed nonzero LC_UUID", () => {
  for (const { arch } of macTargets) {
    const missing = macho(arch).subarray(0, 56);
    missing.writeUInt32LE(1, 16); missing.writeUInt32LE(24, 20);
    assert.throws(() => verifyMacBinary(missing, arch), /UUID/);

    const zero = macho(arch); zero.fill(0, 64, 80);
    assert.throws(() => verifyMacBinary(zero, arch), /UUID/);

    for (const count of [16, 28]) {
      const malformed = macho(arch); malformed.writeUInt32LE(count, 60);
      assert.throws(() => verifyMacBinary(malformed, arch));
    }
    const duplicate = Buffer.concat([macho(arch), macho(arch).subarray(56)]);
    duplicate.writeUInt32LE(3, 16); duplicate.writeUInt32LE(72, 20);
    assert.throws(() => verifyMacBinary(duplicate, arch), /UUID/);
  }
});
test("production assets reject probes, experiments, credentials and symlinks", (t) => {
  const directory = fixture(t);
  writeFileSync(join(directory, "taskpane.html"), '<script data-excel-bootstrap></script><script src="https://appsforoffice.microsoft.com/lib.js"></script>');
  mkdirSync(join(directory, "assets"));
  const code = join(directory, "assets/main.js");
  writeFileSync(code, "normal production"); productionAssetCheck(directory);
  for (const value of ["setup-probe-report", "excel-live-mcp-test-final-sync-delay", "copy_range requires an operation id", "invite-v1." + "a".repeat(43)]) {
    writeFileSync(code, value); assert.throws(() => productionAssetCheck(directory));
  }
  writeFileSync(code, "normal production"); symlinkSync(code, join(directory, "assets/alias.js"));
  assert.throws(() => productionAssetCheck(directory));
});
test("checksum inventory is deterministic, content-bound and includes notices", (t) => {
  const directory = fixture(t);
  mkdirSync(join(directory, "Contents"));
  writeFileSync(join(directory, "Contents/NOTICE.txt"), "fixture notice");
  writeFileSync(join(directory, "Contents/Info.plist"), localInfoPlist());
  const first = bundleChecksums(directory);
  assert.deepEqual(first.map((item) => item.path), ["Contents/Info.plist", "Contents/NOTICE.txt"]);
  assert.deepEqual(bundleChecksums(directory), first);
  writeFileSync(join(directory, "Contents/NOTICE.txt"), "changed");
  assert.notDeepEqual(bundleChecksums(directory), first);
});
