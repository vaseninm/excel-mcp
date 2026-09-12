import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, writeFileSync, existsSync, rmSync, symlinkSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { cleanBuildOutputs } from "./workspace.mjs";

function fixture(t) {
  const root = mkdtempSync(join(tmpdir(), "excel-mcp-workspace-test-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  writeFileSync(join(root, "package.json"), JSON.stringify({
    name: "excel-live-mcp-workspace", private: true,
  }));
  return root;
}

test("cleanup removes only generated outputs and is repeatable", (t) => {
  const root = fixture(t);
  for (const directory of [".build/bin", "addin/dist", "addin/src", ".cache", "node_modules"]) {
    mkdirSync(join(root, directory), { recursive: true });
    writeFileSync(join(root, directory, "keep.txt"), directory);
  }
  cleanBuildOutputs(root);
  cleanBuildOutputs(root);
  assert(!existsSync(join(root, ".build")));
  assert(!existsSync(join(root, "addin/dist")));
  for (const directory of ["addin/src", ".cache", "node_modules"]) {
    assert(existsSync(join(root, directory, "keep.txt")));
  }
});

test("cleanup rejects the wrong workspace before deleting files", (t) => {
  const root = fixture(t);
  mkdirSync(join(root, ".build"));
  writeFileSync(join(root, "package.json"), JSON.stringify({ name: "another-project" }));
  assert.throws(() => cleanBuildOutputs(root), /Refusing cleanup/);
  assert(existsSync(join(root, ".build")));
});

test("cleanup rejects a symlink target or ancestor without partial deletion", (t) => {
  const root = fixture(t);
  const external = fixture(t);
  mkdirSync(join(root, ".build"));
  mkdirSync(join(external, "dist"));
  writeFileSync(join(external, "dist", "keep.txt"), "user data");
  symlinkSync(external, join(root, "addin"), process.platform === "win32" ? "junction" : "dir");
  assert.throws(() => cleanBuildOutputs(root), /symbolic link/);
  assert(existsSync(join(root, ".build")));
  assert(existsSync(join(external, "dist", "keep.txt")));
});
