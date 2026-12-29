import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { lstatSync, mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

export const workspaceRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
export const cleanTargets = Object.freeze([".build", "addin/dist"]);
export const crossBuildTargets = Object.freeze([
  Object.freeze({ goos: "darwin", goarch: "arm64", filename: "excel-live-mcp" }),
  Object.freeze({ goos: "darwin", goarch: "amd64", filename: "excel-live-mcp" }),
  Object.freeze({ goos: "windows", goarch: "amd64", filename: "excel-live-mcp.exe" }),
]);

// Only known build outputs may be removed, never dependencies or host state.
export function cleanBuildOutputs(root = workspaceRoot) {
  const manifest = JSON.parse(readFileSync(join(root, "package.json"), "utf8"));
  if (manifest.name !== "excel-live-mcp-workspace" || manifest.private !== true) {
    throw new Error("Refusing cleanup outside the Excel Live MCP workspace.");
  }
  // Validate every target first, so a rejected symlink cannot cause partial cleanup.
  for (const relative of cleanTargets) {
    let current = root;
    for (const segment of relative.split("/")) {
      current = join(current, segment);
      try {
        if (lstatSync(current).isSymbolicLink()) {
          throw new Error(`Refusing cleanup through a symbolic link: ${relative}`);
        }
      } catch (error) {
        if (error.code !== "ENOENT") throw error;
      }
    }
  }
  for (const relative of cleanTargets) {
    rmSync(join(root, relative), { recursive: true, force: true });
  }
}

export function goEnvironment() {
  const cache = join(workspaceRoot, ".cache", "go-build");
  const modules = join(workspaceRoot, ".cache", "go-mod");
  mkdirSync(cache, { recursive: true });
  mkdirSync(modules, { recursive: true });
  return { ...process.env, GOCACHE: cache, GOMODCACHE: modules, GOTOOLCHAIN: "local" };
}

function run(command, args, options = {}) {
  const result = spawnSync(command, args, {
    cwd: workspaceRoot,
    stdio: "inherit",
    ...options,
  });
  if (result.error) throw result.error;
  if (result.status !== 0) {
    throw new Error(`${command} ${args.join(" ")} failed (${result.signal ?? result.status}).`);
  }
  return result.stdout;
}

function go(...args) {
  return run("go", args, { env: goEnvironment() });
}

function addin(...args) {
  // npm passes its CLI path. Running it via Node avoids Windows shell quoting.
  const npmCLI = process.env.npm_execpath;
  if (!npmCLI) throw new Error("Invoke workspace commands through npm run <command>.");
  run(process.execPath, [npmCLI, "--prefix", "addin", ...args], {
    env: { ...process.env, npm_config_cache: join(workspaceRoot, ".cache", "npm") },
  });
}

const actions = {
  setup() {
    go("version");
    go("mod", "download");
    addin("ci", "--no-audit", "--no-fund");
  },
  test() {
    run(process.execPath, ["--test", "scripts/workspace.test.mjs", "scripts/package-windows.test.mjs"]);
    // internal/setup alone needs more than the default ten minutes.
    go("test", "-timeout", "40m", "./...");
    addin("run", "test");
  },
  lint() {
    const output = run("gofmt", ["-l", "cmd", "internal", "addin"], {
      stdio: ["ignore", "pipe", "inherit"], encoding: "utf8",
    });
    if (output.trim()) throw new Error(`Run npm run format for:\n${output}`);
    go("vet", "./...");
    addin("run", "lint");
  },
  format() {
    run("gofmt", ["-w", "cmd", "internal", "addin"]);
    addin("run", "format");
  },
  typecheck() {
    addin("run", "typecheck");
  },
  build() {
    actions.typecheck();
    addin("run", "build");
    go("test", "-tags", "production", "./addin");
    const output = join(workspaceRoot, ".build", "bin");
    mkdirSync(output, { recursive: true });
    const name = process.platform === "win32" ? "excel-live-mcp.exe" : "excel-live-mcp";
    go("build", "-tags", "production", "-trimpath", "-o", join(output, name), "./cmd/excel-live-mcp");
  },
  crossbuild() {
    actions.typecheck();
    addin("run", "build");
    go("test", "-tags", "production", "./addin");
    const output = join(workspaceRoot, ".build", "release");
    mkdirSync(output, { recursive: true });
    const artifacts = [];
    for (const target of crossBuildTargets) {
      const directory = join(output, `${target.goos}-${target.goarch}`);
      mkdirSync(directory, { recursive: true });
      const file = join(directory, target.filename);
      run("go", [
        "build", "-tags", "production", "-trimpath", "-buildvcs=false",
        "-ldflags=-buildid=", "-o", file, "./cmd/excel-live-mcp",
      ], {
        env: {
          ...goEnvironment(),
          GOOS: target.goos,
          GOARCH: target.goarch,
          CGO_ENABLED: "0",
          GOFLAGS: "-mod=readonly",
        },
      });
      const sha256 = createHash("sha256").update(readFileSync(file)).digest("hex");
      artifacts.push({
        os: target.goos,
        arch: target.goarch,
        path: `${target.goos}-${target.goarch}/${target.filename}`,
        sha256,
      });
    }
    const manifest = {
      schema_version: 1,
      artifacts,
      addin_lock_sha256: createHash("sha256")
        .update(readFileSync(join(workspaceRoot, "addin", "package-lock.json")))
        .digest("hex"),
    };
    writeFileSync(join(output, "manifest.json"), `${JSON.stringify(manifest, null, 2)}\n`);
    process.stdout.write(`Cross-built ${artifacts.length} embedded-asset binaries in ${output}.\n`);
  },
  check() {
    actions.lint();
    actions.typecheck();
    actions.test();
    actions.build();
  },
  clean() {
    cleanBuildOutputs();
    process.stdout.write("Removed generated .build and addin/dist outputs; sources and caches retained.\n");
  },
};

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  try {
    const action = process.argv[2];
    if (!Object.hasOwn(actions, action) || process.argv.length !== 3) {
      throw new Error(`Usage: npm run <${Object.keys(actions).join("|")}>`);
    }
    actions[action]();
  } catch (error) {
    process.stderr.write(`${error.message}\n`);
    process.exitCode = 1;
  }
}
