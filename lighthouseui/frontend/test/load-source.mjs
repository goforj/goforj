import { readFile } from "node:fs/promises";
import ts from "typescript";

// Compile the source with the pinned compiler so tests also run on Vite's Node 20 baseline.
export async function loadSource(url) {
  const source = await readFile(url, "utf8");
  const { outputText } = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.ESNext } });
  const code = outputText.replace('"lucide-vue-next"', JSON.stringify(import.meta.resolve("lucide-vue-next")));
  return import(`data:text/javascript;base64,${Buffer.from(code).toString("base64")}`);
}
