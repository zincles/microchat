import Prism from "prismjs/components/prism-core.js";
import "prismjs/components/prism-markup.js";
import "prismjs/components/prism-css.js";
import "prismjs/components/prism-clike.js";
import "prismjs/components/prism-javascript.js";
import "prismjs/components/prism-bash.js";
import "prismjs/components/prism-c.js";
import "prismjs/components/prism-cpp.js";
import "prismjs/components/prism-csharp.js";
import "prismjs/components/prism-gdscript.js";
import "prismjs/components/prism-glsl.js";
import "prismjs/components/prism-go.js";
import "prismjs/components/prism-java.js";
import "prismjs/components/prism-json.js";
import "prismjs/components/prism-python.js";
import "prismjs/components/prism-rust.js";
import "prismjs/components/prism-sql.js";
import "prismjs/components/prism-typescript.js";
import "prismjs/components/prism-yaml.js";

// Markdown 自己管理 DOM，Prism 只给指定语言的代码生成高亮。
Prism.manual = true;
Prism.languages.insertBefore("gdscript", "keyword", {
  annotation: { pattern: /(^|[^\w])@[a-z_]\w*/i, lookbehind: true, alias: "keyword" },
  "godot-keyword": { pattern: /\b(?:await|super)\b/, alias: "keyword" },
});
Prism.languages.gdshader = Prism.languages.extend("glsl", {});
Prism.languages.insertBefore("gdshader", "keyword", {
  "godot-keyword": { pattern: /\b(?:shader_type|render_mode|uniform|varying|group_uniforms|instance|global)\b/, alias: "keyword" },
  "godot-built-in": { pattern: /\b(?:ALBEDO|ALPHA|COLOR|FRAGCOORD|LIGHT|NORMAL|SCREEN_UV|TEXTURE|TIME|UV|UV2|VERTEX)\b/, alias: "builtin" },
});

export function highlightCode(code: string, language: string): string | undefined {
  // Prism 会归一化不换行空格。保留这类代码和宏占位符的原字符，供显示和复制。
  if (/[\u0000\u00a0]/.test(code) || !Object.hasOwn(Prism.languages, language)) return undefined;
  const grammar = Prism.languages[language];
  if (!grammar || typeof grammar !== "object") return undefined;
  return Prism.highlight(code, grammar, language);
}
