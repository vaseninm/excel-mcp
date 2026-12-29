import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { copyFileSync, existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

import { goEnvironment, workspaceRoot as root } from "./workspace.mjs";

// The same program twice: with a console for assistants, and without one for
// the service, so that no black window appears at sign-in.
export const windowsPrograms = Object.freeze([
  Object.freeze({ name: "excel-live-mcp.exe", flags: "-buildid=", subsystem: 3 }),
  Object.freeze({ name: "excel-live-mcp-service.exe", flags: "-buildid= -H=windowsgui", subsystem: 2 }),
]);

export function readOptions(argv) {
  const options = { version: "0.0.0", programsOnly: false };
  for (let index = 0; index < argv.length; index += 1) {
    if (argv[index] === "--programs-only") options.programsOnly = true;
    else if (argv[index] === "--version" && argv[index + 1]) options.version = argv[(index += 1)];
    else throw new Error("Usage: npm run win:package -- [--version 1.2.3] [--programs-only]");
  }
  if (!/^\d{1,5}\.\d{1,5}\.\d{1,5}$/.test(options.version)) throw new Error("The version must look like 1.2.3.");
  return options;
}

export function verifyWindowsBinary(bytes, subsystem) {
  const header = bytes.length > 64 && bytes.toString("latin1", 0, 2) === "MZ" ? bytes.readUInt32LE(60) : 0;
  if (header === 0 || header + 94 > bytes.length || bytes.toString("latin1", header, header + 4) !== "PE\0\0") {
    throw new Error("Not a Windows program.");
  }
  if (bytes.readUInt16LE(header + 4) !== 0x8664) throw new Error("Unexpected processor architecture.");
  if (bytes.readUInt16LE(header + 24 + 68) !== subsystem) throw new Error("Unexpected console mode.");
}

export function versionSource(version) {
  return `[assembly: System.Reflection.AssemblyVersion("${version}.0")]\n[assembly: System.Reflection.AssemblyFileVersion("${version}.0")]\n[assembly: System.Reflection.AssemblyInformationalVersion("${version}")]\n`;
}

function run(command, args, options = {}) {
  const result = spawnSync(command, args, { cwd: root, stdio: "inherit", ...options });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`${command} failed (${result.signal ?? result.status}).`);
}

function compileWizard(output, version) {
  // The compiler which is part of Windows; the sources keep to its C# 5.
  const framework = join(process.env.SystemRoot ?? "C:\\Windows", "Microsoft.NET", "Framework64", "v4.0.30319");
  const wizard = join(root, "native", "windows", "wizard");
  const generated = join(dirname(output), "Version.cs");
  writeFileSync(generated, versionSource(version));
  run(join(framework, "csc.exe"), [
    "/nologo", "/target:winexe", "/platform:x64", "/optimize+", "/codepage:65001", "/warn:4", "/warnaserror+",
    `/win32icon:${join(root, "native", "windows", "assets", "ExcelMCP.ico")}`, `/win32manifest:${join(wizard, "app.manifest")}`,
    ...["System", "System.Core", "System.Drawing", "System.Windows.Forms", "System.Web.Extensions"].map((name) => `/reference:${name}.dll`),
    `/out:${join(output, "Excel MCP.exe")}`,
    ...readdirSync(wizard).filter((name) => name.endsWith(".cs")).sort().map((name) => join(wizard, name)), generated,
  ]);
}

function compileInstaller(programs, output, version) {
  const candidates = [process.env.ISCC, ...[process.env["ProgramFiles(x86)"], process.env.ProgramFiles].filter(Boolean).map((base) => join(base, "Inno Setup 6", "ISCC.exe"))];
  const compiler = candidates.find((name) => name && existsSync(name));
  if (!compiler) throw new Error("Inno Setup 6.3 or newer is required; set ISCC to its ISCC.exe.");
  run(compiler, ["/Qp", `/DAppVersion=${version}`, `/DSourceFolder=${programs}`, `/DOutputFolder=${output}`, join(root, "native", "windows", "installer", "excel-mcp.iss")]);
}

export function packageWindows({ version, programsOnly }) {
  if (!programsOnly && process.platform !== "win32") {
    throw new Error("The window and the installer are built only on Windows; use --programs-only here.");
  }
  const output = join(root, ".build", "windows", version);
  const programs = join(output, "programs");
  mkdirSync(programs, { recursive: true });
  for (const program of windowsPrograms) {
    const file = join(programs, program.name);
    run("go", ["build", "-tags", "production", "-trimpath", "-buildvcs=false", `-ldflags=${program.flags}`, "-o", file, "./cmd/excel-live-mcp"], {
      env: { ...goEnvironment(), GOOS: "windows", GOARCH: "amd64", CGO_ENABLED: "0", GOFLAGS: "-mod=readonly" },
    });
    verifyWindowsBinary(readFileSync(file), program.subsystem);
  }
  copyFileSync(join(root, "NOTICE"), join(programs, "NOTICE"));
  copyFileSync(join(root, "native", "windows", "assets", "ExcelMCP.ico"), join(programs, "excel-mcp.ico"));
  const results = windowsPrograms.map((program) => join(programs, program.name));
  if (!programsOnly) {
    compileWizard(programs, version);
    compileInstaller(programs, output, version);
    results.push(join(programs, "Excel MCP.exe"), join(output, `ExcelMCP-${version}-windows-x64.exe`));
  }
  writeFileSync(join(output, "SHA256SUMS"), results.map((file) =>
    `${createHash("sha256").update(readFileSync(file)).digest("hex")}  ${file.slice(output.length + 1).replaceAll("\\", "/")}\n`).join(""));
  process.stdout.write(`Unsigned Windows build ${version} is in ${output}.\n`);
  return output;
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  try {
    const options = readOptions(process.argv.slice(2));
    const taskpane = join(dirname(fileURLToPath(import.meta.url)), "..", "addin", "dist", "taskpane.html");
    if (!existsSync(taskpane)) throw new Error("Build the panel first: npm run build.");
    packageWindows(options);
  } catch (error) {
    process.stderr.write(`${error.message}\n`);
    process.exitCode = 1;
  }
}
