import { strict as assert } from "node:assert";
import { test } from "node:test";
import { renderMarkdown } from "../src/utils/markdown.ts";
import { readSource, readBackend, readGlobalCss } from "./helpers/contractSource.ts";

const allOff = Object.freeze({ typeOn: () => false });

test("Markdown 渲染：加粗/斜体/下划线/行内码/删除线/引述；代码段里不转换", () => {
  const h = renderMarkdown("**粗** 与 *斜* 与 _斜_ 与 __下划线__ 与 `code __x__` 与 ~~删~~");
  assert.match(h, /<strong>粗<\/strong>/);
  assert.match(h, /<em>斜<\/em>/);
  assert.match(h, /<u>下划线<\/u>/); // __x__ = 下划线（不是 bold）
  assert.match(h, /<code>code __x__<\/code>/); // 代码段里原样（`__init__` 那类）
  assert.match(h, /<del>删<\/del>/);
  assert.match(renderMarkdown("> OOC：题外话"), /<blockquote>/);
});

test("Markdown 代码块高亮 Godot 与 GLSL，并为任意语言保留可复制的源文本", () => {
  const cases = [
    ["glsl", "vec4 shade() { return vec4(1.0); }", /class="token keyword">vec4/],
    ["gdshader", "shader_type canvas_item;\nvoid fragment() { COLOR = vec4(UV, 0.0, 1.0); }", /class="token godot-keyword keyword">shader_type/],
    ["gdscript", "@export var count := 1\nfunc run():\n\tawait ready", /class="token annotation keyword">@export/],
    ["ts", "const x: number = 1;", /class="token keyword">const/],
  ] as const;
  for (const [language, source, token] of cases) {
    const html = renderMarkdown(`\`\`\`${language}\n${source}\n\`\`\``);
    assert.match(html, token);
    assert.match(html, /<button type="button" class="icon-btn code-copy" aria-label="复制代码"/);
    assert.equal(html.match(/<code\b[^>]*>(.*?)<\/code>/s)?.[1].replace(/<[^>]+>/g, ""), source);
  }
  const source = 'if (a < b && c) { echo("&lt; <script>"); }';
  const unknown = renderMarkdown(`\`\`\`unknown-lang\n${source}\n\`\`\``);
  assert.match(unknown, /aria-label="复制代码"/);
  assert.match(unknown, /a &lt; b &amp;&amp; c/);
  assert.match(unknown, /&amp;lt; &lt;script>/);
  assert.doesNotMatch(unknown, /class="token|<script>/);
  const streaming = renderMarkdown("```javascript\nconst x = 1;\n```", { highlightCode: false });
  assert.match(streaming, /<code class="language-javascript">const x = 1;<\/code>/);
  const disabled = renderMarkdown("```gdscript\nvar x = 1\n```", { typeOn: id => id !== "code_block" });
  assert.match(disabled, /```gdscript/);
  assert.doesNotMatch(disabled, /code-copy/);
});

test("Mermaid：围栏输出延迟渲染占位；关掉 mermaid/代码块能退化", () => {
  const html = renderMarkdown("```mermaid\ngraph TD\nA-->B\n```");
  assert.match(html, /class="mermaid-figure"/, "Mermaid 围栏没有输出图占位");
  assert.ok(html.includes("graph TD"), "Mermaid 源码没保留（流式/无 JS 时要能读）");
  assert.ok(!html.includes("language-mermaid"), "Mermaid 还被当普通代码块");
  assert.ok(!html.includes("\u0000MERMAID"), "占位符漏进 HTML");

  const noMermaid = renderMarkdown("```mermaid\ngraph TD\nA-->B\n```", { typeOn: (id) => id !== "mermaid" });
  assert.match(noMermaid, /<pre><code class="language-mermaid">/, "关掉 Mermaid 应退化成普通代码块");
  assert.ok(noMermaid.includes("graph TD"));

  const noCode = renderMarkdown("```mermaid\ngraph TD\nA-->B\n```", { typeOn: (id) => id !== "code_block" });
  assert.ok(noCode.includes("```mermaid"), "关掉代码块应把围栏原样画出来");

  const withMath = renderMarkdown("```mermaid\ngraph TD\nA[$x$]-->B\n```\n\n$$y^2$$");
  assert.ok(withMath.includes("A[$x$]"), "Mermaid 源码里的 $ 不该被 KaTeX 抽走");
  assert.match(withMath, /katex/, "围栏外的公式仍要渲染");
});

test("Mermaid：动态 import、strict、主题重绘与气泡接线", () => {
  const renderer = readSource("utils/mermaid.ts");
  const bubble = readSource("components/MessageBubble.vue");
  assert.match(renderer, /import\("mermaid"\)/, "Mermaid 没走动态 import（会压进首屏包）");
  assert.match(renderer, /securityLevel:\s*"strict"/, "Mermaid 没开 strict");
  assert.match(renderer, /htmlLabels:\s*false/, "Mermaid 没关 HTML labels");
  assert.match(renderer, /mermaid\.render/, "没有调用 mermaid.render");
  assert.match(bubble, /renderMermaidIn/, "气泡没接 Mermaid 渲染");
  assert.match(bubble, /mc-theme-changed/, "主题切了没重绘 Mermaid");
});

// 2026-11-03 用户报的红色块：模型在正文里写「用 `$$` 包裹」—— 反引号里的 $$ 不是公式开头。
// 旧实现先抓 $$ 再做 Markdown，导致后续所有 $$ 配对错位，最后一大段正文被当成一条畸形公式，
// KaTeX 用 .katex-error 把整段涂红。代码必须先保护，再抽数学定界符。
test("Markdown：行内代码/代码块里的 $$ 不参与块级公式配对", () => {
  const src = "公式块均使用 `$$` 包裹：\n\n---\n\n### 三、使用要点\n\n$$x^2$$\n\n正文 $a+b$。";
  const html = renderMarkdown(src);
  assert.ok(!html.includes("katex-error"), "行内代码里的 $$ 又把公式配对带歪了（整段会变红）");
  assert.match(html, /<code>\$\$<\/code>/, "行内代码没有原样保留");
  assert.match(html, /katex/, "真正的公式没有渲染");

  const fenced = renderMarkdown("```\n$$\n```\n\n$$y^2$$");
  assert.ok(!fenced.includes("katex-error"), "代码块里的 $$ 影响了公式");
  assert.match(fenced, /<code>\$\$/, "代码块内容丢了");

  // 中文标点紧贴闭合 $：必须在这里收口，不能一路吃到下一句。
  const cjk = renderMarkdown("内层函数满足 $u(x) \\to 0$，则公式中的 $x$ 可替换；又如 $A - B$），只有当 $A$ 与 $B$ 不抵消。");
  assert.ok(!cjk.includes("katex-error"), "中文标点后的 $ 仍被吞进公式");
  assert.ok(cjk.includes("内层函数满足"), "正文被误当成公式吞掉");
  assert.ok(cjk.includes("只有当"), "后半句被误当成公式吞掉");
});

// DeepSeek 一类模型写的是 LaTeX display 定界符 \[...\]，不是 $$。
// 最后那个 \boxed{...} 是 KaTeX 原生命令（boxpad/fbox），不是 CSS 卡片。
test("Markdown：\\[...\\] 也是块级公式，\\boxed 走 KaTeX 原生边框", () => {
  const html = renderMarkdown("\\[\\boxed{x^2}\\]");
  assert.match(html, /katex-display/, "\\[...\\] 没被识别成 display math");
  assert.match(html, /boxpad|fbox/, "\\boxed 没被 KaTeX 渲染成框");
  assert.ok(!html.includes("\\["), "字面 \\[ 还露在输出里");
});

test("KaTeX：字体稳定后才显示真实溢出的横向提示", () => {
  const css = readGlobalCss();
  const bubble = readSource("components/MessageBubble.vue");
  assert.match(css, /\.katex-display\s*\{[^}]*overflow-x:\s*auto[^}]*scrollbar-width:\s*none/,
    "布局未稳定时仍可滚动，但不应闪现滚动条");
  assert.match(css, /\.katex-display\.scroll-x\s*\{[^}]*scrollbar-width:\s*thin/,
    "真实溢出的公式需显示横向查看提示");
  assert.match(bubble, /document\.fonts\.ready\.then\(\(\)\s*=>\s*nextTick\(markMathOverflow\)\)/,
    "必须等字体稳定后再测量公式溢出");
});

test("Markdown 渲染：HTML 一律转义、数学走 KaTeX 占位", () => {
  const h = renderMarkdown("<script>alert(1)</script>");
  assert.ok(!h.includes("<script>"));
  assert.ok(h.includes("&lt;script&gt;"));
  assert.ok(renderMarkdown("$x^2$").includes("katex"));
});

test("Markdown：美元金额保留文字，旁边的行内公式正常渲染", () => {
  const pricing = renderMarkdown("每百万 $0.50百万（无缓存时，折合人民币约 3.5 元）；开启上下文缓存后 $0.05 / 百万。", { enabled: true });
  assert.doesNotMatch(pricing, /class="katex/);
  assert.match(pricing, /\$0\.50百万（无缓存时，折合人民币约 3\.5 元）；开启上下文缓存后 \$0\.05 \/ 百万/);

  const mixed = renderMarkdown("价格 $5 到 $10；每百万 $0.50，公式$x+1$，数式$2x$，常数$3$。", { enabled: true });
  assert.match(mixed, /价格 \$5 到 \$10；每百万 \$0\.50，公式/);
  assert.equal([...mixed.matchAll(/class="katex"/g)].length, 3);
  assert.match(mixed, /<annotation[^>]*>x\+1<\/annotation>/);
  assert.match(mixed, /<annotation[^>]*>2x<\/annotation>/);
  assert.match(mixed, /<annotation[^>]*>3<\/annotation>/);
});

test("markdown 逐类型关掉时：原样显示（不是渲染成别的、也不是吃掉标记）", () => {
  const cases = [
    ["粗体", "**粗**", "**粗**"],
    ["斜体", "*斜*", "*斜*"],
    ["删除线", "~~删~~", "~~删~~"],
    ["标题", "# 标题", "# 标题"],
    ["引用", "> 引文", "> 引文"],
    ["分隔线", "---", "---"],
    ["行内代码", "用 `code` 吧", "用 `code` 吧"],
    ["链接", "[名](https://a.b)", "[名](https://a.b)"],
    ["图片", "![说明](https://a.b/x.png)", "![说明](https://a.b/x.png)"],
    ["自动链接", "看 https://a.b/c", "看 https://a.b/c"],
    ["下划线", "__划__", "__划__"],
  ];
  for (const [label, src, want] of cases) {
    const html = renderMarkdown(src, allOff);
    assert.ok(html.includes(want), `${label}：关掉后该原样显示 ${want}，得到 ${html}`);
  }
});

test("markdown 逐类型关掉时：块级语法不再变成元素、但换行留着", () => {
  const list = renderMarkdown("- a\n- b", allOff);
  assert.ok(!list.includes("<ul>") && !list.includes("<li>"), `列表还在解析：${list}`);
  assert.ok(list.includes("- a") && list.includes("- b"), list);
  assert.ok(list.includes("<br>"), "块级原文必须把换行留住（否则一坨挤成一行）");

  const table = renderMarkdown("| a | b |\n| - | - |\n| 1 | 2 |", allOff);
  assert.ok(!table.includes("<table>"), `表格还在解析：${table}`);
  assert.ok(table.includes("| a | b |"), table);

  const code = renderMarkdown("```js\nlet x = 1;\n```", allOff);
  assert.ok(!code.includes("<code") && !code.includes("<pre>"), `代码块还在解析：${code}`);
  assert.ok(code.includes("```js"), code);
});

test("markdown 逐类型关掉时：只关那一类，别的照常渲染", () => {
  const noBold = { typeOn: (id: string) => id !== "bold" };
  const html = renderMarkdown("**粗** 和 *斜*", noBold);
  assert.ok(html.includes("**粗**"), `粗体关了该原样：${html}`);
  assert.ok(html.includes("<em>斜</em>"), `斜体没关，该照常渲染：${html}`);

  const noTable = { typeOn: (id: string) => id !== "table" };
  const mixed = renderMarkdown("| a |\n| - |\n| 1 |\n\n**粗**", noTable);
  assert.ok(!mixed.includes("<table>"), `表格关着还在解析：${mixed}`);
  assert.ok(mixed.includes("<strong>粗</strong>"), `表格之外的粗体该照常：${mixed}`);
});

test("markdown 总开关关掉：整段原文 + 换行保留", () => {
  const html = renderMarkdown("**粗**\n# 标题", { enabled: false });
  assert.ok(!html.includes("<strong>"), html);
  assert.ok(!html.includes("<h1>"), html);
  assert.ok(html.includes("**粗**") && html.includes("# 标题"), html);
  assert.ok(html.includes("<br>"), "总开关关掉也要留住换行");
});

test("markdown 数学：关掉时**保留原始定界符**（$a$ 不许被改成 \\(a\\)）", () => {
  const noMath = { typeOn: (id: string) => id !== "katex" };
  // ⚠ 这条是踩出来的：`String.replace` 的替换串里 `$$` 是转义序列，
  // 最早那版把 `$$x^2$$` 悄悄吃成了 `$x^2$` —— 不报错，只是内容少了一半。
  assert.ok(renderMarkdown("$$x^2$$", noMath).includes("$$x^2$$"), "display 数学该原样");
  assert.ok(renderMarkdown("式中 $a+b$ 这样", noMath).includes("$a+b$"), "单 $ 该原样（别换成 \\(…\\)）");
  assert.ok(renderMarkdown(String.raw`式中 \(a+b\) 这样`, noMath).includes(String.raw`\(a+b\)`), "行内 \\(…\\) 该原样");
  // 开着的数学仍是 KaTeX（不是"关掉才不渲染"的反面漏了）。
  assert.ok(renderMarkdown("$$x^2$$").includes("katex"), "数学开着的该渲染成 KaTeX");
});

test("markdown 转义：关掉任何类型都不影响 XSS 那道门", () => {
  // 裸 HTML 从来就不解析：我们**先行转义** `&` 与 `<`。
  const html = renderMarkdown("<script>alert(1)</script>", allOff);
  assert.ok(!html.includes("<script>"), `转义被绕过了：${html}`);
  assert.ok(html.includes("&lt;script&gt;"), html);
  const html2 = renderMarkdown("<img src=x onerror=alert(1)>");
  assert.ok(!html2.includes("<img src=x"), `转义被绕过了：${html2}`);
});

test("markdown 类型清单：前端的 FALLBACK 与后端 MarkdownTypes 对得上", () => {
  const go = readBackend("internal/config/prefs.go");
  const registry = go.slice(go.indexOf("var MarkdownTypes = []MarkdownType{")
    , go.indexOf("// markdownTypeIDs"));
  const ids = [...registry.matchAll(/\{ID:\s*"([\w]+)"/g)].map((m) => m[1]);
  assert.ok(ids.length >= 10, `后端类型清单看起来没解析出来：${ids}`);

  // `renderMarkdown` 认识的每一类（BLOCK_TYPES / INLINE_TYPES 的键 + 这几个特例）
  const js = readSource("utils/markdown.ts");
  const blockKeys = [...js.slice(js.indexOf("const BLOCK_TYPES"), js.indexOf("// 行内语法"))
    .matchAll(/^\s{2}(\w+):\s*"/gm)].map((m) => m[1]);
  const inlineKeys = [...js.slice(js.indexOf("const INLINE_TYPES"), js.indexOf("// buildMarked"))
    .matchAll(/^\s{2}(\w+):\s*"/gm)].map((m) => m[1]);
  const handled = new Set([...blockKeys, ...inlineKeys,
    "breaks", "katex", "underline", "link", "autolink", "mermaid"]);

  for (const id of ids) {
    assert.ok(handled.has(id), `后端有类型 ${id}，但 markdown.js 不认识它（那个开关点了没反应）`);
  }
});

test("公式比列宽时给提示（不能只是右缘一刀切）", () => {
  const bubble = readSource("components/MessageBubble.vue");
  const css = readGlobalCss().replace(/\/\*[\s\S]*?\*\//g, "");
  assert.match(bubble, /scrollWidth\s*>\s*el\.clientWidth/, "没有量公式是否真的溢出");
  assert.match(bubble, /classList\.toggle\("scroll-x"/, "没给溢出的公式挂提示类");
  assert.match(css, /\.katex-display\.scroll-x\s*\{[^}]*box-shadow/, "提示类没有视觉实现");
  assert.match(css, /\.katex-display\s*\{[^}]*margin:\s*0\.8em 0[^}]*padding-bottom:\s*0\.3em/,
    "KaTeX 块上下仍太挤（margin/padding 没放宽）");
});

// 2026-11-07 用户报：列表项里的 `$$…$$` 块解析成 raw `$$`。
// 根因是"缩进 4 格先当代码块保护"把列表续行吞了；缩进代码交给 marked 自己判断。
test("Markdown：列表项里缩进的 $$ 块进入 KaTeX，而不是 <pre><code>", () => {
  const html = renderMarkdown("*   **情况 A**\n    若曲线 $L$ 为 $x=1$：\n    $$\n    \\int_L f(x,y) \\, ds = 1\n    $$\n    注：$a<b$");
  assert.match(html, /<ul>\s*<li>/, "列表项没解析");
  assert.ok(!html.includes("$$"), "raw $$ 还留在输出里");
  assert.ok(!/<pre><code>/.test(html), "列表续行被吞成代码块");
  assert.match(html, /katex-display/, "display 公式没有走 KaTeX");
  assert.match(html, /katex/, "行内公式没有走 KaTeX");
});

// 2026-11-07：中文里 `都**“引号内容”**` 不满足 CommonMark flanking，会露出 raw **。
test("Markdown：中文标点前的 ** 粗体也能解析", () => {
  const html = renderMarkdown('无论是哪一类，计算的核心思想都是**“化曲为直，转化为定积分”**。');
  assert.ok(!html.includes("**"), "还露着 raw **");
  assert.match(html, /<strong>“化曲为直，转化为定积分”<\/strong>/, "中文引号粗体没解析");
});

test("正文 Markdown 表格有外框、表头和列线；吃满阅读列", () => {
  const css = readGlobalCss();
  assert.match(css, /\.msg \.text table \{[^}]*width:\s*100%[^}]*border:\s*1px solid/, "Markdown 表格没有吃满宽度");
  assert.match(css, /\.msg \.text th,\s*\.msg \.text td \{[^}]*border:\s*1px solid/, "Markdown 表格没有列线");
  assert.match(css, /\.msg \.text th \{[^}]*background:\s*var\(--md-surface-container\)/, "Markdown 表头没有底色");
});
