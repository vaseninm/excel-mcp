import { readFile, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { compile } from "json-schema-to-typescript";

const scriptDirectory = dirname(fileURLToPath(import.meta.url));
const addinDirectory = resolve(scriptDirectory, "..");
const schemaPath = resolve(addinDirectory, "../shared/schemas/protocol.json");
const outputPath = resolve(addinDirectory, "src/bridge/protocol.generated.ts");

const schema = JSON.parse(await readFile(schemaPath, "utf8"));
const generated = await compile(schema, "Protocol", {
  bannerComment:
    "/* This file is generated from shared/schemas/protocol.json. Do not edit it directly. */",
  unreachableDefinitions: true,
  strictIndexSignatures: true,
});
const output = `${generated.trimEnd()}\n`;

if (process.argv.includes("--check")) {
  const existing = await readFile(outputPath, "utf8").catch(() => "");
  if (existing !== output) {
    throw new Error(
      "Generated protocol types are stale. Run: npm --prefix addin run generate:protocol",
    );
  }
} else {
  await writeFile(outputPath, output, "utf8");
}
