import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { chmodSync, copyFileSync, lstatSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, utimesSync, writeFileSync } from "node:fs";
import { dirname, isAbsolute, join, normalize, resolve, sep } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
export const macTargets = Object.freeze([
  Object.freeze({ arch: "arm64", swift: "arm64", cpu: 0x0100000c }),
  Object.freeze({ arch: "amd64", swift: "x86_64", cpu: 0x01000007 }),
]);
const sources = ["WizardWire", "WizardMaintenance", "WizardExecutable", "WizardProcessBridge", "WizardPresentation", "WizardDesign", "WizardWindow", "ExcelMCPMain"];
const iconSource = join(root, "native/macos/assets/ExcelMCP.icns");
const fixedDate = new Date("2026-01-01T00:00:00Z");
const forbiddenAssets = /(?:pair|addin|invite)-v1\.[A-Za-z0-9_-]{43}|copy_range requires an operation id|Executed the confirmed restricted Office\.js script|excel-live-mcp-test-final-sync-delay|excel-live-mcp-setup-probe-v1|setup-probe-report|VITE_(?:PAIRING_SECRET|ADDIN_CREDENTIAL|BOOTSTRAP_INVITATION)/;

export function localInfoPlist(version = "0.0.0") {
  if (!/^\d{1,5}\.\d{1,5}\.\d{1,5}$/.test(version)) throw new Error("Invalid local artifact version.");
  return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>local.excel-live-mcp</string>
<key>CFBundleName</key><string>Excel MCP</string>
<key>CFBundleDisplayName</key><string>Excel MCP (Local Test)</string>
<key>CFBundleExecutable</key><string>ExcelMCP</string>
<key>CFBundleIconFile</key><string>ExcelMCP.icns</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>${version}</string>
<key>CFBundleVersion</key><string>1</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
<key>NSHighResolutionCapable</key><true/>
<key>ExcelMCPLocalTest</key><true/>
</dict></plist>
`;
}

export function assertSafeDirectory(name) {
  if (!isAbsolute(name) || normalize(name) !== name) throw new Error("A native absolute directory is required.");
  let current = sep;
  for (const part of name.split(sep).filter(Boolean)) {
    current = join(current, part);
    const info = lstatSync(current);
    const stickyRoot = info.uid === 0 && (info.mode & 0o7000) === 0o1000;
    if (!info.isDirectory() || info.isSymbolicLink() ||
        (info.uid !== 0 && info.uid !== process.getuid()) ||
        ((!stickyRoot && (info.mode & 0o7022) !== 0) || (stickyRoot && (info.mode & 0o6000) !== 0))) {
      throw new Error("Unsafe native build directory; no cleanup or overwrite was attempted.");
    }
  }
}

export function freshOutput(name) {
  if (!isAbsolute(name) || normalize(name) !== name) throw new Error("A fresh absolute output directory is required.");
  assertSafeDirectory(dirname(name));
  mkdirSync(name, { mode: 0o700 }); // Exclusive; never adopt or delete an existing target.
  return name;
}

export function verifyMacBinary(bytes, arch) {
  const target = macTargets.find((item) => item.arch === arch);
  if (!target || bytes.length < 32 || bytes.readUInt32LE(0) !== 0xfeedfacf || bytes.readUInt32LE(4) !== target.cpu) {
    throw new Error("Unexpected Mach-O architecture.");
  }
  const commands = bytes.readUInt32LE(16), size = bytes.readUInt32LE(20);
  if (commands > 4096 || size > bytes.length - 32) throw new Error("Invalid Mach-O command budget.");
  let offset = 32, minimum, uuid;
  for (let index = 0; index < commands; index += 1) {
    if (offset + 8 > 32 + size) throw new Error("Incomplete Mach-O command.");
    const command = bytes.readUInt32LE(offset), count = bytes.readUInt32LE(offset + 4);
    if (count < 8 || count % 4 || count > 32 + size - offset) throw new Error("Invalid Mach-O command.");
    if (command === 0x24 || command === 0x32) {
      if (minimum !== undefined || count < (command === 0x32 ? 24 : 16) ||
          command === 0x32 && bytes.readUInt32LE(offset + 8) !== 1) throw new Error("Unexpected deployment metadata.");
      minimum = bytes.readUInt32LE(offset + (command === 0x32 ? 12 : 8));
    }
    if (command === 0x1b) {
      if (uuid !== undefined || count !== 24) throw new Error("Invalid or duplicate Mach-O build UUID (LC_UUID).");
      const value = bytes.subarray(offset + 8, offset + 24);
      if (value.every((byte) => byte === 0)) throw new Error("Invalid zero Mach-O build UUID (LC_UUID).");
      const hex = value.toString("hex");
      uuid = `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
    }
    offset += count;
  }
  if (offset !== 32 + size || minimum === undefined || minimum > 0x000d0000) {
    throw new Error("Binary exceeds the declared macOS 13 deployment target.");
  }
  if (uuid === undefined) throw new Error("Missing Mach-O build UUID (LC_UUID).");
  return { architecture: arch, minimum_macos: `${minimum >>> 16}.${(minimum >>> 8) & 255}.${minimum & 255}`, build_uuid: uuid };
}

export function verifyMacIcon(bytes) {
  if (bytes.length < 8 || bytes.length > 8 * 1024 * 1024 || bytes.toString("ascii", 0, 4) !== "icns" || bytes.readUInt32BE(4) !== bytes.length) throw new Error("Invalid native application icon.");
  const types = new Set();
  let offset = 8;
  while (offset < bytes.length) {
    if (offset + 8 > bytes.length) throw new Error("Incomplete native icon resource.");
    const type = bytes.toString("ascii", offset, offset + 4), length = bytes.readUInt32BE(offset + 4);
    if (length < 8 || length > bytes.length - offset || types.has(type)) throw new Error("Invalid native icon resource.");
    types.add(type); offset += length;
  }
  if (!["ic07", "ic08", "ic09", "ic10"].every((type) => types.has(type))) throw new Error("Missing high-resolution native icon resources.");
}

export function productionAssetCheck(directory) {
  const taskpane = readFileSync(join(directory, "taskpane.html"), "utf8");
  if (!taskpane.includes("data-excel-bootstrap") || !taskpane.includes("appsforoffice.microsoft.com") ||
      taskpane.indexOf("data-excel-bootstrap") > taskpane.indexOf("appsforoffice.microsoft.com")) {
    throw new Error("Production bootstrap isolation is missing.");
  }
  for (const relative of regularFiles(directory)) {
    if (forbiddenAssets.test(readFileSync(join(directory, relative), "utf8"))) throw new Error("Diagnostic, experimental or credential data found in production assets.");
  }
}

function regularFiles(directory, prefix = "") {
  const files = [];
  for (const name of readdirSync(directory).sort()) {
    const relative = prefix ? `${prefix}/${name}` : name;
    const info = lstatSync(join(directory, name));
    if (info.isSymbolicLink()) throw new Error("Symlinks are not packaging inputs.");
    if (info.isDirectory()) files.push(...regularFiles(join(directory, name), relative));
    else if (info.isFile() && info.nlink === 1) files.push(relative);
    else throw new Error("Unexpected packaging input type.");
  }
  return files;
}

export function bundleChecksums(bundle) {
  return regularFiles(bundle).map((path) => ({ path, sha256: createHash("sha256").update(readFileSync(join(bundle, path))).digest("hex") }));
}

function run(command, args, options = {}) {
  const result = spawnSync(command, args, { cwd: root, stdio: "inherit", ...options });
  if (result.error || result.status !== 0) throw new Error("A required local build/verification command failed; partial artifacts were retained.");
  return result.stdout;
}

function developerDirectory(name) {
  assertSafeDirectory(dirname(name));
  try { mkdirSync(name, { mode: 0o700 }); } catch (error) { if (error.code !== "EEXIST") throw error; }
  assertSafeDirectory(name);
  return name;
}

function normalizeBundleTimes(directory) {
  for (const name of readdirSync(directory).sort()) {
    const full = join(directory, name);
    if (lstatSync(full).isDirectory()) normalizeBundleTimes(full);
    utimesSync(full, fixedDate, fixedDate);
  }
  utimesSync(directory, fixedDate, fixedDate);
}

export function packageMac({ output, version = "0.0.0" } = {}) {
  if (process.platform !== "darwin") throw new Error("Mac packaging requires a Mac developer host; Go crossbuild remains separate.");
  localInfoPlist(version);
  verifyMacIcon(readFileSync(iconSource));
  const buildRoot = developerDirectory(join(root, ".build"));
  const destination = output ? freshOutput(output) : mkdtempSync(join(buildRoot, "mac-local-"));
  chmodSync(destination, 0o700);
  const cache = developerDirectory(join(root, ".cache"));
  const goCache = developerDirectory(join(cache, "go-build"));
  const swiftCache = developerDirectory(join(cache, "swift-module-cache"));
  const environment = { ...process.env, TZ: "UTC", GOTOOLCHAIN: "local", GOCACHE: goCache, GOFLAGS: "-mod=readonly", CGO_ENABLED: "0" };
  for (const key of Object.keys(environment)) {
    if (key.startsWith("VITE_EXCEL_LIVE_MCP_INTEGRATION_") || /^VITE_(PAIRING_SECRET|ADDIN_CREDENTIAL|BOOTSTRAP_INVITATION)$/.test(key)) delete environment[key];
  }
  for (const flag of ["COPY_RANGE", "OFFICEJS", "OFFICEJS_SYNC_PROBE", "SETUP_PROBE"]) environment[`VITE_EXCEL_LIVE_MCP_INTEGRATION_${flag}`] = "0";
  run("npm", ["--prefix", "addin", "run", "typecheck"], { env: environment });
  run("npm", ["--prefix", "addin", "run", "build"], { env: environment });
  productionAssetCheck(join(root, "addin/dist"));
  run("go", ["test", "-tags", "production", "./addin"], { env: environment });
  const artifacts = [];
  for (const target of macTargets) {
    const directory = join(destination, target.arch);
    mkdirSync(directory, { mode: 0o700 });
    const bundle = join(directory, "Excel MCP.app");
    for (const relative of ["", "Contents", "Contents/MacOS", "Contents/Resources"]) mkdirSync(join(bundle, relative), { mode: 0o755 });
    const binaries = join(bundle, "Contents/MacOS");
    // Keep the content-derived Go build ID and Apple's default linker UUID.
    // Removing either breaks launch on macOS 26; neither needs random UUIDs.
    run("go", ["build", "-tags", "production", "-trimpath", "-buildvcs=false", "-o", join(binaries, "excel-live-mcp"), "./cmd/excel-live-mcp"], { env: { ...environment, GOOS: "darwin", GOARCH: target.arch } });
    const swiftArguments = ["-swift-version", "6", "-O", "-whole-module-optimization", "-gnone", "-target", `${target.swift}-apple-macos13`, "-module-cache-path", swiftCache];
    run("swiftc", [...swiftArguments, ...sources.map((name) => `native/macos/launcher/${name}.swift`), "-o", join(binaries, "ExcelMCP")], { env: environment });
    run("swiftc", [...swiftArguments, "native/macos/ssl-trust/TrustBoundary.swift", "native/macos/ssl-trust/main.swift", "-o", join(binaries, "excel-mcp-trust")], { env: environment });
    const payloads = ["ExcelMCP", "excel-live-mcp", "excel-mcp-trust"].map((name) => {
      const filename = join(binaries, name);
      chmodSync(filename, 0o755);
      return { name, ...verifyMacBinary(readFileSync(filename), target.arch) };
    });
    writeFileSync(join(bundle, "Contents/Info.plist"), localInfoPlist(version), { mode: 0o644 });
    run("/usr/bin/plutil", ["-lint", join(bundle, "Contents/Info.plist")], { env: environment });
    copyFileSync(join(root, "NOTICE"), join(bundle, "Contents/Resources/NOTICE.txt"));
    chmodSync(join(bundle, "Contents/Resources/NOTICE.txt"), 0o644);
    copyFileSync(iconSource, join(bundle, "Contents/Resources/ExcelMCP.icns"));
    chmodSync(join(bundle, "Contents/Resources/ExcelMCP.icns"), 0o644);
    writeFileSync(join(bundle, "Contents/Resources/LOCAL-TEST.txt"), "Excel MCP local-test artifact. Not distribution-signed/notarized. First installation, repair/uninstall and live acceptance remain in progress.\nNo Gatekeeper bypass, signing identity, Apple account, Keychain mutation or publication is performed by this build.\nThe user artifact contains its Go executable and production Add-in assets; developer toolchains are not runtime prerequisites.\nProject/third-party redistribution terms and existing MVP acceptance gates remain open; see NOTICE.\n", { mode: 0o644 });
    normalizeBundleTimes(bundle);
    const checksum = bundleChecksums(bundle);
    const archive = join(destination, `Excel-MCP-local-test-${target.arch}.zip`);
    run("/usr/bin/zip", ["-X", "-q", "-r", archive, "Excel MCP.app"], { cwd: directory, env: environment });
    artifacts.push({ architecture: target.arch, bundle: `${target.arch}/Excel MCP.app`, payloads, files: checksum, archive: `Excel-MCP-local-test-${target.arch}.zip`, archive_sha256: createHash("sha256").update(readFileSync(archive)).digest("hex") });
  }
  const toolchains = {
    go: run("go", ["version"], { env: environment, stdio: ["ignore", "pipe", "inherit"], encoding: "utf8" }).trim(),
    swift: run("swiftc", ["--version"], { env: environment, stdio: ["ignore", "pipe", "inherit"], encoding: "utf8" }).trim(),
    macos_sdk: run("/usr/bin/xcrun", ["--sdk", "macosx", "--show-sdk-version"], { env: environment, stdio: ["ignore", "pipe", "inherit"], encoding: "utf8" }).trim(),
    node: process.version,
  };
  const manifest = { schema_version: 1, version, artifact_status: "local-test", developer_id_signed: false, notarized: false, deployment_target: "13.0", toolchains_required_by_user: false, live_acceptance_verified: false, unfinished_workflows: ["first-install", "repair", "uninstall", "detailed-gui-setup"], toolchains, addin_lock_sha256: createHash("sha256").update(readFileSync(join(root, "addin/package-lock.json"))).digest("hex"), artifacts };
  writeFileSync(join(destination, "manifest.json"), JSON.stringify(manifest, null, 2) + "\n", { mode: 0o600 });
  return destination;
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  try {
    const args = process.argv.slice(2);
    if (args.length !== 0 && (args.length !== 2 || args[0] !== "--output-dir")) throw new Error("Usage: node scripts/package-macos.mjs [--output-dir <new-absolute-directory>]");
    const destination = packageMac({ output: args[1] });
    process.stdout.write(`Two local-test Mac bundles/archives built in ${destination}. No signing, trust changes or publication.\n`);
  } catch (error) { process.stderr.write(error.message + "\n"); process.exitCode = 1; }
}
