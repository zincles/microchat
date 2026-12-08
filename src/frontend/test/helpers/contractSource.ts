import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const FRONTEND_ROOT = fileURLToPath(new URL("../../", import.meta.url));
export const SOURCE_ROOT = join(FRONTEND_ROOT, "src");
const BACKEND_ROOT = join(FRONTEND_ROOT, "../backend");

export function readSource(path: string): string {
  return readFileSync(join(SOURCE_ROOT, path), "utf8");
}

export function readFrontend(path: string): string {
  return readFileSync(join(FRONTEND_ROOT, path), "utf8");
}

export function readBackend(path: string): string {
  return readFileSync(join(BACKEND_ROOT, path), "utf8");
}

// 按页面入口的全局样式顺序读取，并展开本地 CSS 导入。
export function readGlobalCss(): string {
  const index = readFrontend("index.html");
  const sheets = [...index.matchAll(/<link\s+rel="stylesheet"\s+href="([^"]+\.css)"/g)].map((match) => match[1]);
  const start = sheets.indexOf("./src/assets/main.css");
  assert.ok(start >= 0, "缺少全局样式入口");

  function readSheet(file: string): string {
    return readFileSync(file, "utf8").replace(/@import\s+"(\.\/[^"]+\.css)";/g, (_, path: string) =>
      readSheet(join(dirname(file), path)));
  }

  return sheets.slice(start).map((sheet) => readSheet(join(FRONTEND_ROOT, sheet))).join("\n");
}

export function componentTag(source: string, name: string): string {
  const tag = source.match(new RegExp("<" + name + "\\b(?:\"[^\"]*\"|'[^']*'|[^\"'>])*?>"));
  assert.ok(tag, "没有挂载 " + name);
  return tag[0];
}
