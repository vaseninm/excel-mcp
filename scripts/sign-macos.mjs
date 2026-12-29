import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { chmodSync, copyFileSync, lstatSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { isAbsolute, join, normalize, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { assertSafeDirectory, bundleChecksums, freshOutput, localInfoPlist, macTargets, verifyMacBinary, verifyMacIcon } from "./package-macos.mjs";

const payloadNames = ["ExcelMCP", "excel-live-mcp", "excel-mcp-trust"];
const files = ["Contents/Info.plist", ...payloadNames.map((name) => `Contents/MacOS/${name}`), "Contents/Resources/LOCAL-TEST.txt", "Contents/Resources/NOTICE.txt", "Contents/Resources/ExcelMCP.icns"].sort();
const maximumReply = 1024 * 1024;
const sha256 = (bytes) => createHash("sha256").update(bytes).digest("hex");

export function signingSource(source) {
  if (typeof source !== "string" || !isAbsolute(source) || normalize(source) !== source) throw new Error("A native packaged source directory is required.");
  assertSafeDirectory(source);
  const metadata = join(source, "manifest.json"), info = lstatSync(metadata);
  if (!info.isFile() || info.isSymbolicLink() || info.nlink !== 1 || info.size > 65536 || info.mode & 0o7022 ||
      info.uid !== 0 && info.uid !== process.getuid()) throw new Error("Unsafe packaging manifest.");
  let manifest;
  try { manifest = JSON.parse(readFileSync(metadata, "utf8")); }
  catch { throw new Error("Invalid packaging manifest; no raw content is reported."); }
  if (manifest.schema_version !== 1 || manifest.artifact_status !== "local-test" || manifest.developer_id_signed !== false ||
      manifest.notarized !== false || manifest.deployment_target !== "13.0" || manifest.artifacts?.length !== 2) throw new Error("Only a complete local-test packaging output is a signing input.");
  for (const target of macTargets) {
    const artifact = manifest.artifacts.find((item) => item.architecture === target.arch);
    const bundle = join(source, target.arch, "Excel MCP.app");
    assertSafeDirectory(bundle);
    const current = bundleChecksums(bundle);
    if (!artifact || artifact.bundle !== `${target.arch}/Excel MCP.app` || JSON.stringify(current) !== JSON.stringify(artifact.files) ||
        JSON.stringify(current.map((item) => item.path)) !== JSON.stringify(files) ||
        readFileSync(join(bundle, "Contents/Info.plist"), "utf8") !== localInfoPlist(manifest.version)) throw new Error("Packaged source content changed or is unsupported.");
    verifyMacIcon(readFileSync(join(bundle, "Contents/Resources/ExcelMCP.icns")));
    for (const path of files) {
      const value = lstatSync(join(bundle, path));
      if (value.uid !== 0 && value.uid !== process.getuid() || value.mode & 0o7022 || value.nlink !== 1) throw new Error("Unsafe payload metadata.");
      if (path.startsWith("Contents/MacOS/")) {
        if (!(value.mode & 0o111)) throw new Error("Non-executable native payload.");
        verifyMacBinary(readFileSync(join(bundle, path)), target.arch);
      }
    }
  }
  return manifest;
}

export function signingPlan(source) {
  const manifest = signingSource(source);
  return { schema_version: 1, action: "sign-and-notarize-candidate", source_version: manifest.version,
    writes_source: false, requires_fresh_output: true, requires_explicit_sign_and_upload_confirmation: true,
    credentials: "existing-keychain-profile-only", password_or_private_key_in_argv: false,
    stages: ["copy-exact-verified-payloads", "sign-native-payloads", "sign-bundle", "verify-developer-id-team-runtime-timestamp", "archive-and-submit-to-apple", "staple-and-validate-ticket", "gatekeeper-assessment", "candidate-checksum-report"],
    publishes_artifact: false, installs_application: false, changes_ssl_trust: false,
    public_release_ready: false, live_acceptance_verified: false };
}

export function verifySignatureEvidence(text, team) {
  if (typeof text !== "string" || text.length > maximumReply || !/^[A-Z0-9]{10}$/.test(team) ||
      !/^Authority=Developer ID Application: .+$/m.test(text) ||
      !text.split("\n").includes(`TeamIdentifier=${team}`) ||
      !/flags=0x[0-9a-f]+\([^)]*\bruntime\b[^)]*\)/i.test(text) ||
      !/^Timestamp=.+$/m.test(text) || /^Timestamp=(?:none|not set|0)$/im.test(text) || /^Signature=adhoc$/m.test(text)) throw new Error("Developer ID/team/runtime/timestamp evidence is not verified.");
}

// notarytool's flat JSON is bounded and duplicate-key checked, including
// escaped aliases. No response message/path or Keychain profile is reported.
export function notaryResult(text) {
  if (typeof text !== "string" || Buffer.byteLength(text) > 65536) throw new Error("Invalid bounded notary response.");
  let offset = 0;
  const whitespace = () => { while (/\s/.test(text[offset] ?? "") && offset < text.length) offset += 1; };
  const take = (character) => { whitespace(); if (text[offset++] !== character) throw new Error("Invalid notary response."); };
  const string = () => {
    whitespace(); const start = offset; take('"');
    while (offset < text.length) {
      const value = text[offset++];
      if (value === '"') { const result = JSON.parse(text.slice(start, offset)); if (result.length > 4096) throw new Error("Oversized notary field."); return result; }
      if (value === "\\") offset += 1;
    }
    throw new Error("Incomplete notary response.");
  };
  take("{"); whitespace(); const values = new Map();
  while (text[offset] !== "}") {
    const key = string(); take(":"); const value = string();
    if (values.has(key) || values.size >= 8) throw new Error("Duplicate notary response field.");
    values.set(key, value); whitespace();
    if (text[offset] === "}") break;
    take(","); whitespace();
    if (text[offset] === "}") throw new Error("Invalid trailing notary comma.");
  }
  take("}"); whitespace();
  const id = values.get("id"), status = values.get("status");
  if (offset !== text.length || !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(id ?? "") ||
      !["Accepted", "Invalid", "In Progress"].includes(status)) throw new Error("Unknown notary outcome; inspect manually before any resubmission.");
  return { id, status };
}

function nativeRun(command, args, options = {}) {
  const result = spawnSync(command, args, { stdio: ["ignore", "pipe", "pipe"], encoding: "utf8", maxBuffer: maximumReply,
    timeout: command === "/usr/bin/xcrun" ? 650000 : 120000, ...options });
  return { status: result.status, stdout: result.stdout ?? "", stderr: result.stderr ?? "", failed: Boolean(result.error) };
}

export function signMacCandidate(options, run = nativeRun) {
  const { source, output, identity, team, profile, confirmSignAndUpload } = options;
  if (confirmSignAndUpload !== true || !/^[0-9a-f]{40}$/i.test(identity ?? "") || !/^[A-Z0-9]{10}$/.test(team ?? "") ||
      !/^[A-Za-z0-9][A-Za-z0-9._ -]{0,79}$/.test(profile ?? "")) throw new Error("Explicit signing/upload confirmation, exact identity, team and existing Keychain profile are required. No password/key argument is accepted.");
  const manifest = signingSource(source);
  freshOutput(output);
  const report = { schema_version: 1, source_version: manifest.version, artifact_status: "candidate-incomplete", public_release_ready: false,
    live_acceptance_verified: false, publishes_artifact: false, changes_ssl_trust: false, steps: [], artifacts: [] };
  const checkpoint = () => writeFileSync(join(output, "signing-report.json"), JSON.stringify(report, null, 2) + "\n", { mode: 0o600 });
  const step = (arch, action, command, args, extra = {}) => {
    const receipt = { architecture: arch, action, state: "intent" }; report.steps.push(receipt); checkpoint();
    const result = run(command, args, extra);
    if (result.failed || result.status !== 0) { receipt.state = "unknown-or-failed"; checkpoint(); throw new Error("Candidate verification stopped; original artifacts and partial output are retained. No automatic retry or submission replay."); }
    receipt.state = "command-completed"; checkpoint(); return result;
  };
  checkpoint();
  for (const target of macTargets) {
    const original = join(source, target.arch, "Excel MCP.app"), directory = join(output, target.arch), bundle = join(directory, "Excel MCP.app");
    mkdirSync(directory, { mode: 0o700 });
    for (const relative of ["", "Contents", "Contents/MacOS", "Contents/Resources"]) mkdirSync(join(bundle, relative), { mode: 0o755 });
    for (const path of files) {
      copyFileSync(join(original, path), join(bundle, path)); chmodSync(join(bundle, path), path.startsWith("Contents/MacOS/") ? 0o755 : 0o644);
    }
    const sourceArtifact = manifest.artifacts.find((item) => item.architecture === target.arch);
    if (JSON.stringify(bundleChecksums(bundle)) !== JSON.stringify(sourceArtifact.files)) throw new Error("Source changed during candidate copy; no signing was attempted for this copy.");
    writeFileSync(join(bundle, "Contents/Resources/LOCAL-TEST.txt"), "Excel MCP signing/notarization candidate. Not a public release. Full first-install/repair/uninstall, clean-user/Intel runtime, legal and MVP gates remain open.\nThis candidate's actual signing, ticket and assessment evidence is recorded only in the accompanying signing-report.json. A partial run is not verified.\nNo application installation, SSL trust change, Gatekeeper bypass or publication is part of this pipeline.\n", { mode: 0o644 });
    for (const name of payloadNames) step(target.arch, "sign-payload", "/usr/bin/codesign", ["--force", "--options", "runtime", "--timestamp", "--sign", identity, join(bundle, "Contents/MacOS", name)]);
    step(target.arch, "sign-bundle", "/usr/bin/codesign", ["--force", "--options", "runtime", "--timestamp", "--sign", identity, bundle]);
    for (const path of [...payloadNames.map((name) => join(bundle, "Contents/MacOS", name)), bundle]) {
      step(target.arch, "verify-signature", "/usr/bin/codesign", ["--verify", "--strict", "--verbose=2", path]);
      const proof = step(target.arch, "inspect-signature", "/usr/bin/codesign", ["--display", "--verbose=4", path]);
      verifySignatureEvidence(proof.stderr + proof.stdout, team);
    }
    const submissionArchive = join(directory, "notary-submission.zip");
    step(target.arch, "archive-submission", "/usr/bin/zip", ["-X", "-q", "-r", submissionArchive, "Excel MCP.app"], { cwd: directory });
    const submission = { architecture: target.arch, action: "notary-submit", state: "intent" }; report.steps.push(submission); checkpoint();
    const result = run("/usr/bin/xcrun", ["notarytool", "submit", submissionArchive, "--keychain-profile", profile, "--wait", "--timeout", "600s", "--output-format", "json", "--no-progress"]);
    let outcome;
    try { outcome = notaryResult(result.stdout); } catch { submission.state = "unknown"; checkpoint(); throw new Error("Unknown notary submission outcome; inspect this submission manually. No automatic resubmit."); }
    submission.submission_id = outcome.id; submission.state = outcome.status === "Accepted" && result.status === 0 && !result.failed ? "accepted" : "not-accepted-or-pending"; checkpoint();
    if (submission.state !== "accepted") throw new Error("Notary submission is rejected or pending; no stapling/publication or automatic resubmit.");
    step(target.arch, "staple-ticket", "/usr/bin/xcrun", ["stapler", "staple", bundle]);
    step(target.arch, "validate-ticket", "/usr/bin/xcrun", ["stapler", "validate", bundle]);
    step(target.arch, "verify-stapled-bundle", "/usr/bin/codesign", ["--verify", "--strict", "--verbose=2", bundle]);
    step(target.arch, "gatekeeper-assessment", "/usr/sbin/spctl", ["--assess", "--type", "execute", "--verbose=2", bundle]);
    const archive = join(output, `Excel-MCP-signed-candidate-${target.arch}.zip`);
    step(target.arch, "archive-candidate", "/usr/bin/zip", ["-X", "-q", "-r", archive, "Excel MCP.app"], { cwd: directory });
    report.artifacts.push({ architecture: target.arch, bundle: `${target.arch}/Excel MCP.app`, developer_id_signed: true, team_verified: team,
      notarized: true, stapled_ticket_validated: true, gatekeeper_assessment_passed: true, archive_sha256: sha256(readFileSync(archive)), files: bundleChecksums(bundle) });
    checkpoint();
  }
  report.artifact_status = "signed-notarized-local-test-candidate"; checkpoint();
  return report;
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  try {
    const args = process.argv.slice(2), options = {};
    for (let index = 0; index < args.length; index += 1) {
      const flag = args[index];
      if (flag === "--confirm-sign-and-upload") { if (options.confirmSignAndUpload) throw new Error("Duplicate option."); options.confirmSignAndUpload = true; continue; }
      const fields = { "--source-dir": "source", "--output-dir": "output", "--identity-sha1": "identity", "--team-id": "team", "--notary-profile": "profile" };
      if (flag === "--plan") { if (options.plan) throw new Error("Duplicate option."); options.plan = true; continue; }
      if (!fields[flag] || options[fields[flag]] !== undefined || !args[index + 1] || args[index + 1].startsWith("--")) throw new Error("Invalid option; use --plan --source-dir <packaged-directory>, or explicit fresh-output/identity/team/profile/--confirm-sign-and-upload options. No password/private-key options exist.");
      options[fields[flag]] = args[++index];
    }
    if (options.plan && !options.confirmSignAndUpload) process.stdout.write(JSON.stringify(signingPlan(options.source), null, 2) + "\n");
    else {
      if (options.plan || process.platform !== "darwin") throw new Error("Signing requires an explicit Mac execution, not a plan invocation.");
      signMacCandidate(options);
      process.stdout.write("Candidate signing/ticket/assessment checks completed. No public release, installation or publication is claimed.\n");
    }
  } catch (error) { process.stderr.write(error.message + "\n"); process.exitCode = 1; }
}
