/** Emit public declarations with relative imports, without exposing checkout aliases. */
import ts from "../web/node_modules/typescript/lib/typescript.js";
import { readFile, readdir, writeFile } from "node:fs/promises";
import { resolve, relative, dirname, sep } from "node:path";
import { fileURLToPath } from "node:url";
const root = resolve(dirname(fileURLToPath(import.meta.url)), ".."),
  web = resolve(root, "web");
const config = ts.readConfigFile(
  resolve(web, "tsconfig.json"),
  ts.sys.readFile,
);
const parsed = ts.parseJsonConfigFileContent(config.config, ts.sys, web);
const out = resolve(root, "packages/core-ui/types/assistant-ui");
const program = ts.createProgram(
  [resolve(web, "src/features/assistant/ui/index.ts")],
  {
    ...parsed.options,
    noEmit: false,
    declaration: true,
    emitDeclarationOnly: true,
    noEmitOnError: true,
    rootDir: resolve(web, "src"),
    outDir: out,
  },
);
const diagnostics = ts.getPreEmitDiagnostics(program);
if (diagnostics.length) {
  process.stderr.write(
    ts.formatDiagnosticsWithColorAndContext(diagnostics, {
      getCurrentDirectory: () => web,
      getCanonicalFileName: (f) => f,
      getNewLine: () => "\n",
    }),
  );
  process.exit(1);
}
program.emit();
async function visit(directory) {
  for (const item of await readdir(directory, { withFileTypes: true })) {
    const path = resolve(directory, item.name);
    if (item.isDirectory()) await visit(path);
    else if (item.name.endsWith(".d.ts")) {
      const source = await readFile(path, "utf8");
      const result = source.replace(
        /(["'])@(shared|platform|features|generated)\/([^"']+)\1/g,
        (_match, quote, area, name) => {
          let target = relative(dirname(path), resolve(out, area, name))
            .split(sep)
            .join("/");
          if (!target.startsWith(".")) target = "./" + target;
          return quote + target + quote;
        },
      );
      if (result !== source) await writeFile(path, result);
    }
  }
}
await visit(out);
