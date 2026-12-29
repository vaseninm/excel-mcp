import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { bundleChecksums, localInfoPlist, macTargets } from "./package-macos.mjs";
import { notaryResult, signMacCandidate, signingPlan, verifySignatureEvidence } from "./sign-macos.mjs";

const team = "ABCDE12345", identity = "a".repeat(40), profile = "fixture-not-real";
const signature = `CodeDirectory v=20500 flags=0x10000(runtime)\nAuthority=Developer ID Application: Fixture (${team})\nTeamIdentifier=${team}\nTimestamp=Oct 4 2026\n`;
const response = '{"id":"11111111-2222-3333-4444-555555555555","status":"Accepted","message":"DO-NOT-DISPLAY"}';

function fixture(t) {
  const directory = mkdtempSync(join(realpathSync(tmpdir()), "excel-mcp-sign-fixture-"));
  t.after(() => rmSync(directory, { recursive: true, force: true }));
  const source = join(directory, "source"); mkdirSync(source, { mode: 0o700 });
  const artifacts = [];
  for (const target of macTargets) {
    const bundle = join(source, target.arch, "Excel MCP.app");
    mkdirSync(join(bundle, "Contents/MacOS"), { recursive: true, mode: 0o755 });
    mkdirSync(join(bundle, "Contents/Resources"), { mode: 0o755 });
    writeFileSync(join(bundle, "Contents/Info.plist"), localInfoPlist());
    for (const name of ["ExcelMCP", "excel-live-mcp", "excel-mcp-trust"]) {
      const bytes = Buffer.alloc(80); bytes.writeUInt32LE(0xfeedfacf, 0); bytes.writeUInt32LE(target.cpu, 4); bytes.writeUInt32LE(2, 16); bytes.writeUInt32LE(48, 20);
      bytes.writeUInt32LE(0x32, 32); bytes.writeUInt32LE(24, 36); bytes.writeUInt32LE(1, 40); bytes.writeUInt32LE(0x000d0000, 44);
      bytes.writeUInt32LE(0x1b, 56); bytes.writeUInt32LE(24, 60);
      Buffer.from("0123456789ab3def8123456789abcdef", "hex").copy(bytes, 64);
      writeFileSync(join(bundle, "Contents/MacOS", name), bytes, { mode: 0o755 });
    }
    writeFileSync(join(bundle, "Contents/Resources/NOTICE.txt"), "fixture notice");
    writeFileSync(join(bundle, "Contents/Resources/LOCAL-TEST.txt"), "fixture local-test warning");
    writeFileSync(join(bundle, "Contents/Resources/ExcelMCP.icns"), readFileSync(new URL("../native/macos/assets/ExcelMCP.icns", import.meta.url)));
    artifacts.push({ architecture: target.arch, bundle: `${target.arch}/Excel MCP.app`, files: bundleChecksums(bundle) });
  }
  const manifest = { schema_version: 1, version: "0.0.0", artifact_status: "local-test", developer_id_signed: false, notarized: false, deployment_target: "13.0", artifacts };
  writeFileSync(join(source, "manifest.json"), JSON.stringify(manifest), { mode: 0o600 });
  return { source, output: join(directory, "candidate"), identity, team, profile, confirmSignAndUpload: true };
}
function fakeRun(calls, failAt) {
  return (command, args, options) => {
    calls.push({ command, args, options });
    if (failAt === "notary" && args[0] === "notarytool") return { status: 1, stdout: "", stderr: "DO-NOT-DISPLAY", failed: false };
    if (failAt === "signature" && args[0] === "--display") return { status: 0, stdout: "", stderr: "Signature=adhoc", failed: false };
    if (command === "/usr/bin/zip") writeFileSync(args[3], "fixture archive");
    return { status: 0, stdout: args[0] === "notarytool" ? response : "", stderr: args[0] === "--display" ? signature : "", failed: false };
  };
}
test("Developer ID evidence rejects ad-hoc, foreign team, absent runtime or timestamp", () => {
  verifySignatureEvidence(signature, team);
  for (const invalid of ["Signature=adhoc", signature.replace(team, "ZZZZZ12345").replace(team, "ZZZZZ12345"), signature.replace("runtime", "none"), signature.replace("Timestamp=", "Unknown="), signature.replace("Timestamp=Oct 4 2026", "Timestamp=none")]) assert.throws(() => verifySignatureEvidence(invalid, team));
});
test("notary JSON is bounded, duplicate-aware and retains only ID/status", () => {
  assert.deepEqual(notaryResult(response), { id: "11111111-2222-3333-4444-555555555555", status: "Accepted" });
  for (const invalid of [response.replace('"status":', '"status":"Invalid","status":'), response.replace('"status":', '"sta\\u0074us":"Invalid","status":'), response.replace('"Accepted"', '"Success"'), response.replace('"Accepted"', "true"), response + "{}", response.replace(/}$/, ",}"), "x".repeat(65537)]) assert.throws(() => notaryResult(invalid));
});
test("plan is read-only and signing is refused before output without explicit authority", (t) => {
  const options = fixture(t), calls = [];
  assert.equal(signingPlan(options.source).publishes_artifact, false);
  assert.throws(() => signMacCandidate({ ...options, confirmSignAndUpload: false }, fakeRun(calls)));
  assert.equal(calls.length, 0);
  for (const changes of [{ identity: "-" }, { team: "wrong" }, { profile: "profile; shell" }]) assert.throws(() => signMacCandidate({ ...options, ...changes }, fakeRun(calls)));
  assert.equal(calls.length, 0);
});
test("mock-only candidate pipeline preserves source and validates ticket/assessment before report", (t) => {
  const options = fixture(t), calls = [];
  const before = readFileSync(join(options.source, "manifest.json"));
  const result = signMacCandidate(options, fakeRun(calls));
  assert.equal(result.artifact_status, "signed-notarized-local-test-candidate");
  assert.equal(result.public_release_ready, false); assert.equal(result.publishes_artifact, false);
  assert.equal(result.artifacts.length, 2);
  assert.deepEqual(readFileSync(join(options.source, "manifest.json")), before);
  assert(!JSON.stringify(result).includes("DO-NOT-DISPLAY")); assert(!JSON.stringify(result).includes(profile));
  assert(calls.every((call) => ["/usr/bin/codesign", "/usr/bin/xcrun", "/usr/bin/zip", "/usr/sbin/spctl"].includes(call.command)));
  assert(calls.filter((call) => call.args[0] === "notarytool").every((call) => call.args.includes("--keychain-profile") && !call.args.includes("--password") && !call.args.includes("--key")));
  assert.equal(calls.filter((call) => call.args[0] === "notarytool").length, 2);
  assert.equal(calls.filter((call) => call.args[0] === "stapler" && call.args[1] === "validate").length, 2);
  assert.equal(calls.filter((call) => call.command === "/usr/sbin/spctl").length, 2);
});
test("unknown submission and invalid signature stop without replay, stapling or second architecture", (t) => {
  for (const failure of ["notary", "signature"]) {
    const options = fixture(t), calls = [];
    assert.throws(() => signMacCandidate(options, fakeRun(calls, failure)));
    assert.equal(calls.filter((call) => call.args[0] === "notarytool").length, failure === "notary" ? 1 : 0);
    assert.equal(calls.filter((call) => call.args[0] === "stapler").length, 0);
    const report = JSON.parse(readFileSync(join(options.output, "signing-report.json")));
    assert.equal(report.artifact_status, "candidate-incomplete"); assert.equal(report.artifacts.length, 0);
    assert(!JSON.stringify(report).includes("DO-NOT-DISPLAY"));
    assert.throws(() => signMacCandidate(options, fakeRun(calls))); // Existing partial output is never adopted.
  }
});
test("tampered source prevents all signing and Apple submission", (t) => {
  const options = fixture(t), calls = [];
  writeFileSync(join(options.source, "arm64/Excel MCP.app/Contents/Resources/NOTICE.txt"), "changed");
  assert.throws(() => signMacCandidate(options, fakeRun(calls))); assert.equal(calls.length, 0);
});
test("a matching checksum cannot authorise a payload without LC_UUID", (t) => {
  for (const { arch } of macTargets) for (const name of ["ExcelMCP", "excel-live-mcp", "excel-mcp-trust"]) {
    const options = fixture(t), calls = [];
    const bundle = join(options.source, arch, "Excel MCP.app");
    const path = join(bundle, "Contents/MacOS", name);
    const bytes = readFileSync(path).subarray(0, 56);
    bytes.writeUInt32LE(1, 16); bytes.writeUInt32LE(24, 20);
    writeFileSync(path, bytes);
    const manifestPath = join(options.source, "manifest.json");
    const manifest = JSON.parse(readFileSync(manifestPath, "utf8"));
    manifest.artifacts.find((artifact) => artifact.architecture === arch).files = bundleChecksums(bundle);
    writeFileSync(manifestPath, JSON.stringify(manifest));
    assert.throws(() => signingPlan(options.source), /UUID/);
    assert.throws(() => signMacCandidate(options, fakeRun(calls)), /UUID/);
    assert.equal(calls.length, 0); assert.equal(existsSync(options.output), false);
  }
});
