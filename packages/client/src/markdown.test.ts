import { describe, expect, it } from "vite-plus/test";
import {
  looseFences,
  parseInline,
  parseMarkdown,
  reuseBlocks,
  safeHref,
  type Block,
  type Inline,
  type ListBlock,
} from "./markdown";

/** Inlines in a compact notation: `<b>`, `<i>`, `<c>` for code, `<a href>`; text as it is. */
const inl = (nodes: readonly Inline[]): string =>
  nodes
    .map((node) => {
      switch (node.kind) {
        case "text":
          return node.text;
        case "code":
          return `<c>${node.text}</c>`;
        case "strong":
          return `<b>${inl(node.children)}</b>`;
        case "em":
          return `<i>${inl(node.children)}</i>`;
        case "link":
          return `<a ${node.href}>${inl(node.children)}</a>`;
      }
    })
    .join("");

const listOf = (list: ListBlock): string =>
  `${list.ordered ? `ol${list.start}` : "ul"}[${list.items
    .map(
      (item) =>
        (item.checked === undefined ? "" : item.checked ? "[x]" : "[ ]") +
        inl(item.content) +
        item.lists.map(listOf).join(""),
    )
    .join("|")}]`;

const block = (one: Block): string => {
  switch (one.kind) {
    case "paragraph":
      return `p:${inl(one.content)}`;
    case "heading":
      return `h${one.level}:${inl(one.content)}`;
    case "code":
      return `code(${one.lang})${one.closed ? "" : "…"}:${one.text}`;
    case "rule":
      return "hr";
    case "list":
      return listOf(one);
    case "quote":
      return `q(${one.blocks.map(block).join(";")})`;
    case "table": {
      const row = (cells: Inline[][]) => cells.map(inl).join("|");
      const align = one.align.map((a) => a ?? "-").join(",");
      return `table[${align}][${row(one.header)}]${one.rows.map((r) => `[${row(r)}]`).join("")}`;
    }
  }
};

const inline = (source: string): string => inl(parseInline(source));
const blocks = (source: string): string[] => parseMarkdown(source).map(block);

describe("inline Markdown", () => {
  it.each([
    ["plain text stays", "plain text stays"],
    ["", ""],
    // Code.
    ["run `cargo test` now", "run <c>cargo test</c> now"],
    ["``a ` b``", "<c>a ` b</c>"],
    ["`` `tick` ``", "<c>`tick`</c>"],
    ["`*not bold*`", "<c>*not bold*</c>"],
    ["`<b>&amp;</b>`", "<c><b>&amp;</b></c>"],
    ["a `line\nbreak` b", "a <c>line break</c> b"],
    // A space on one side only is part of the code.
    ["`ab `", "<c>ab </c>"],
    ["` ab`", "<c> ab</c>"],
    // Bold and italics.
    ["**bold** and *italic*", "<b>bold</b> and <i>italic</i>"],
    ["__bold__ and _italic_", "<b>bold</b> and <i>italic</i>"],
    ["***both***", "<b><i>both</i></b>"],
    ["**bold with *italic* inside**", "<b>bold with <i>italic</i> inside</b>"],
    ["*italic with **bold** inside*", "<i>italic with <b>bold</b> inside</i>"],
    ["***a* b**", "<b><i>a</i> b</b>"],
    ["**`code` in bold**", "<b><c>code</c> in bold</b>"],
    // `*` works inside a word; `_` does not.
    ["un*frigging*believable", "un<i>frigging</i>believable"],
    ["*foo*bar", "<i>foo</i>bar"],
    ["a_b_ c", "a_b_ c"],
    ["_foo_bar", "_foo_bar"],
    // What is not emphasis.
    ["2 * 3 * 4", "2 * 3 * 4"],
    ["snake_case_name and __init__.py", "snake_case_name and <b>init</b>.py"],
    ["a_b_c", "a_b_c"],
    ["src/*.ts and *.md", "src/*.ts and *.md"],
    ["a ** b ** c", "a ** b ** c"],
    ["x * a* y", "x * a* y"],
    ["a *\tb* c", "a *\tb* c"],
    ["a *\nb* c", "a *\nb* c"],
    ["\\*not italic\\*", "*not italic*"],
    ["\\`not code\\`", "`not code`"],
    ["a \\ b", "a \\ b"],
    // Links.
    ["[docs](https://example.com/a)", "<a https://example.com/a>docs</a>"],
    ["[docs](http://example.com)", "<a http://example.com/>docs</a>"],
    ['[t](https://example.com "A title")', "<a https://example.com/>t</a>"],
    ["[t](<https://example.com/a b>)", "<a https://example.com/a%20b>t</a>"],
    ["[**bold** link](https://example.com)", "<a https://example.com/><b>bold</b> link</a>"],
    [
      "[wiki](https://en.wikipedia.org/wiki/Rust_(language))",
      "<a https://en.wikipedia.org/wiki/Rust_(language)>wiki</a>",
    ],
    ["see https://example.com/x.", "see <a https://example.com/x>https://example.com/x</a>."],
    ["(https://example.com)", "(<a https://example.com/>https://example.com</a>)"],
    ["<https://example.com/a>", "<a https://example.com/a>https://example.com/a</a>"],
    // A link's label holds no other link.
    ["[https://a.example](https://b.example)", "<a https://b.example/>https://a.example</a>"],
    // Not links: only http and https are followed.
    ["[x](javascript:alert(1))", "[x](javascript:alert(1))"],
    ["[x](JaVaScRiPt:alert(1))", "[x](JaVaScRiPt:alert(1))"],
    ["[x]( javascript:alert(1))", "[x]( javascript:alert(1))"],
    [
      "[x](data:text/html,<script>alert(1)</script>)",
      "[x](data:text/html,<script>alert(1)</script>)",
    ],
    ["[x](vbscript:msgbox)", "[x](vbscript:msgbox)"],
    ["[x](file:///etc/passwd)", "[x](file:///etc/passwd)"],
    ["[x](/relative/path)", "[x](/relative/path)"],
    ["[x](//evil.example)", "[x](//evil.example)"],
    ["[x](mailto:a@b.c)", "[x](mailto:a@b.c)"],
    ["<javascript:alert(1)>", "<javascript:alert(1)>"],
    ["xhttps://example.com", "xhttps://example.com"],
    ["[x] (https://example.com)", "[x] (<a https://example.com/>https://example.com</a>)"],
    ["[a]xhttps://y.example)", "[a]xhttps://y.example)"],
    ["[a](https://x.example y)", "[a](<a https://x.example/>https://x.example</a> y)"],
    // What comes before the link plays no part in it.
    ["[](https://x.example) first", "<a https://x.example/></a> first"],
    ["][b](https://x.example)", "]<a https://x.example/>b</a>"],
    ["(https://y.example '[z')", "(<a https://y.example/>https://y.example</a> '[z')"],
    ["'[t](<https://a.example/ ')", "'[t](<<a https://a.example/>https://a.example/</a> ')"],
    [') [a](https://x.example "t)', ') [a](<a https://x.example/>https://x.example</a> "t)'],
    // HTML is text.
    ["<script>alert(1)</script>", "<script>alert(1)</script>"],
    ['<img src=x onerror="alert(1)">', '<img src=x onerror="alert(1)">'],
    ["<b>bold?</b>", "<b>bold?</b>"],
    ["<!-- comment -->", "<!-- comment -->"],
    // Entities become the characters they stand for, as text.
    ["&lt;script&gt; &amp; &quot;x&quot; &apos;y&apos;", "<script> & \"x\" 'y'"],
    ["&#60;b&#62; &#x3C;i&#x3e;", "<b> <i>"],
    ["&#0; &#xD800; &#1114112;", "� � �"],
    // The ends of the ranges a code point may take.
    ["&#1; &#x10FFFF; &#xD7FF; &#xDFFF; &#xE000;", "\u0001 \u{10ffff} ퟿ � "],
    ["&nope; &amp &; AT&T", "&nope; &amp &; AT&T"],
    ["a&nbsp;b", "a b"],
    // Unclosed constructs show as written.
    ["`unclosed code", "`unclosed code"],
    ["**unclosed bold", "**unclosed bold"],
    ["*unclosed italic", "*unclosed italic"],
    ["[unclosed link", "[unclosed link"],
    ["[label](https://example.com", "[label](<a https://example.com/>https://example.com</a>"],
    ["[label](", "[label]("],
    ["[label]", "[label]"],
    ["![image](https://example.com/a.png)", "!<a https://example.com/a.png>image</a>"],
    // A backtick run that found no closer once is not searched for again.
    ["`a \\``", "`a ``"],
    ["[t](<https://a.example)", "[t](<<a https://a.example/>https://a.example</a>)"],
    ['[t](https://a.example "title)', '[t](<a https://a.example/>https://a.example</a> "title)'],
    ["<https://a b>", "<<a https://a/>https://a</a> b>"],
    // A bracket opened inside the address keeps its closer.
    ["https://a.example/[x].", "<a https://a.example/[x]>https://a.example/[x]</a>."],
  ])("%j", (source, expected) => {
    expect(inline(source)).toBe(expected);
  });

  it("links only what a browser would follow as http or https", () => {
    expect(safeHref("https://example.com/a?b=c#d")).toBe("https://example.com/a?b=c#d");
    expect(safeHref("  HTTP://EXAMPLE.com  ")).toBe("http://example.com/");
    for (const address of [
      "javascript:alert(1)",
      "java\nscript:alert(1)",
      "\u0001javascript:alert(1)",
      "data:text/html,x",
      "ftp://example.com",
      "https://",
      "http://exa mple.com",
      "//example.com",
      "example.com",
      "",
    ]) {
      expect(safeHref(address), address).toBeUndefined();
    }
  });

  it("follows a link target or an address only within 2048 characters", () => {
    const address = (length: number, middle = ""): string => {
      const head = `https://x.example/${middle}`;
      return head + "a".repeat(length - head.length);
    };
    const link = (href: string, label = href): Inline => ({
      kind: "link",
      href,
      children: [{ kind: "text", text: label }],
    });
    const text = (written: string): Inline => ({ kind: "text", text: written });
    const first = (source: string): Inline | undefined => parseInline(source)[0];

    // A destination: its `)` may sit right past the reach; a pair of parentheses inside does not stretch it.
    expect(first(`[a](${address(2048)})`)).toEqual(link(address(2048), "a"));
    expect(first(`[a](${address(2049, "()")})`)).toEqual(text("[a]("));
    expect(first(`[a](<${address(2047, "()")}>)`)).toEqual(link(address(2047, "()"), "a"));
    expect(first(`[a](<${address(2048, "()")}>)`)).toEqual(text("[a](<"));
    // A title counts towards the reach, and has a reach of its own.
    expect(first(`[a](https://x.example "${"t".repeat(2040)}")`)).toEqual(text("[a]("));
    expect(first(`[a](https://x.example ")${"t".repeat(2046)}")`)).toEqual(
      link("https://x.example/", "a"),
    );
    expect(first(`[a](https://x.example ")${"t".repeat(2047)}")`)).toEqual(text("[a]("));
    // An address in angle brackets.
    expect(first(`<${address(2047)}>`)).toEqual(link(address(2047)));
    expect(first(`<${address(2048)}>`)).toEqual(text("<"));
    // A bare address is cut at the reach, and an unmatched bracket at its end still goes.
    expect(parseInline(`${address(2047)})(`)).toEqual([link(address(2047)), text(")(")]);
    expect(parseInline(`${address(2047)}][`)).toEqual([link(address(2047)), text("][")]);
  });

  it("stops nesting at a fixed depth instead of following the text all the way down", () => {
    const deep = `${"*a _b ".repeat(40)}x${" b_ a*".repeat(40)}`;
    const depth = (nodes: readonly Inline[]): number =>
      Math.max(0, ...nodes.map((node) => ("children" in node ? 1 + depth(node.children) : 0)));
    expect(depth(parseInline(deep))).toBeLessThanOrEqual(8);
    // Everything is still there, as text.
    expect(inline(deep).replace(/<\/?[bi]>/g, "")).toContain("x");
  });

  it("reads the text past the nesting limit as written", () => {
    // Seven levels: a link, then six kinds of emphasis; the innermost code stays text.
    expect(inline("[***a ___b **c __d *e _f `x`_ e* d__ c** b___ a***](https://x.example)")).toBe(
      "<a https://x.example/><b><i>a <b><i>b <b>c <b>d <i>e <i>f `x`</i> e</i> d</b> c</b> b</i></b> a</i></b></a>",
    );
    // An empty label past the limit leaves no empty text behind.
    const empty = parseInline(
      "***a ___b **c __d *e _f [](https://x.example)_ e* d__ c** b___ a***",
    );
    expect(inl(empty)).toBe(
      "<b><i>a <b><i>b <b>c <b>d <i>e <i>f <a https://x.example/></a></i> e</i> d</b> c</b> b</i></b> a</i></b>",
    );
    expect(JSON.stringify(empty)).not.toContain('"text":""');
  });
});

describe("Markdown blocks", () => {
  it.each([
    ["", []],
    ["\n\n  \n", []],
    ["One line.", ["p:One line."]],
    ["Two lines\nof one paragraph.", ["p:Two lines\nof one paragraph."]],
    ["First.\n\nSecond.\n\n\nThird.", ["p:First.", "p:Second.", "p:Third."]],
    ["Windows\r\nline ends.\r\n\r\nNext.", ["p:Windows\nline ends.", "p:Next."]],
    // Headings.
    ["# Title", ["h1:Title"]],
    ["### Third level ###", ["h3:Third level"]],
    ["###### Six", ["h6:Six"]],
    ["####### Seven is text", ["p:####### Seven is text"]],
    ["#hashtag", ["p:#hashtag"]],
    ["#", ["p:#"]],
    ["# C# and F#", ["h1:C# and F#"]],
    ["# a#", ["h1:a#"]],
    ["# a\t#", ["h1:a"]],
    ["### ###", ["h3:"]],
    ["## With `code` and **bold**", ["h2:With <c>code</c> and <b>bold</b>"]],
    ["Text\n## Heading\nMore", ["p:Text", "h2:Heading", "p:More"]],
    // Code.
    ["```\nlet a = 1;\n```", ["code():let a = 1;"]],
    ["```rust\nfn main() {}\n```", ["code(rust):fn main() {}"]],
    ["```ts title=x\n1\n```", ["code(ts):1"]],
    ["~~~\ntilde\n~~~", ["code():tilde"]],
    ["````\n```\ninner\n```\n````", ["code():```\ninner\n```"]],
    ["```\n**not bold** <b>&amp;</b>\n```", ["code():**not bold** <b>&amp;</b>"]],
    ["```\n\n  indented\n\n```", ["code():\n  indented\n"]],
    ["Before\n```\ncode\n```\nAfter", ["p:Before", "code():code", "p:After"]],
    ["  ```\n  in\n    deeper\n  ```", ["code():in\n  deeper"]],
    ["```inline``` is not a fence", ["p:<c>inline</c> is not a fence"]],
    // A line indented less than its fence loses only the indent it has.
    ["  ```\n x\nab\n  ```", ["code():x\nab"]],
    // Lists.
    ["- one\n- two", ["ul[one|two]"]],
    ["* one\n+ two", ["ul[one|two]"]],
    ["1. one\n2. two", ["ol1[one|two]"]],
    ["3) three\n4) four", ["ol3[three|four]"]],
    ["- one\n\n- two\n\n- three", ["ul[one|two|three]"]],
    ["- one\n  continued\n- two", ["ul[one\ncontinued|two]"]],
    ["- a\n  - b\n  - c\n- d", ["ul[aul[b|c]|d]"]],
    ["1. a\n   - b\n2. c", ["ol1[aul[b]|c]"]],
    ["- a\n    1. b\n        - c", ["ul[aol1[bul[c]]]"]],
    ["- **bold** and `code`", ["ul[<b>bold</b> and <c>code</c>]"]],
    ["Intro:\n- one\n- two\n\nOutro.", ["p:Intro:", "ul[one|two]", "p:Outro."]],
    ["- a\n1. b", ["ul[a]", "ol1[b]"]],
    ["- a\n  1. b", ["ul[aol1[b]]"]],
    // A list nests under its last item, and never above its first.
    ["- a\n- b\n  - c", ["ul[a|bul[c]]"]],
    ["  - a\n- b", ["ul[a|b]"]],
    ["- a\n\t- b", ["ul[aul[b]]"]],
    ["- a\n# h", ["ul[a]", "h1:h"]],
    ["- a\n---", ["ul[a]", "hr"]],
    ["1. a\n\n```\ncode\n```\n\n2. b", ["ol1[a]", "code():code", "ol2[b]"]],
    ["-not a list", ["p:-not a list"]],
    ["1.not a list", ["p:1.not a list"]],
    ["**bold** start", ["p:<b>bold</b> start"]],
    ["*italic* start", ["p:<i>italic</i> start"]],
    // Rules.
    ["---", ["hr"]],
    ["***", ["hr"]],
    ["_ _ _", ["hr"]],
    ["   ---", ["hr"]],
    ["    ---", ["p:    ---"]],
    ["above\n\n---\n\nbelow", ["p:above", "hr", "p:below"]],
    ["--", ["p:--"]],
    // What this reader does not know shows as written.
    // Block quotes.
    ["> quoted", ["q(p:quoted)"]],
    [">tight\n> two **lines**", ["q(p:tight\ntwo <b>lines</b>)"]],
    ["> # Title\n> - a\n> - b", ["q(h1:Title;ul[a|b])"]],
    ["> outer\n> > inner", ["q(p:outer;q(p:inner))"]],
    ["Before\n> quoted\n\nAfter", ["p:Before", "q(p:quoted)", "p:After"]],
    ["> ```\n> code\n> ```", ["q(code():code)"]],
    ["    > indented is text", ["p:    > indented is text"]],
    // Tables.
    ["| a | b |\n|---|---|\n| 1 | 2 |", ["table[-,-][a|b][1|2]"]],
    ["a | b\n:-|-:\n1 | 2\n3", ["table[left,right][a|b][1|2][3|]"]],
    [
      "| a | b |\n|:-:|---|\n| **x** | `y` |\n\nAfter",
      ["table[center,-][a|b][<b>x</b>|<c>y</c>]", "p:After"],
    ],
    ["| a | b |\n|---|---|\n| 1 \\| x | 2 | extra |", ["table[-,-][a|b][1 | x|2]"]],
    ["| a | b |", ["p:| a | b |"]],
    ["| a | b |\n|---|", ["p:| a | b |\n|---|"]],
    // A table needs no blank line before it: it ends the paragraph above, as on GitHub.
    ["| a |\n| b |\n|---|", ["p:| a |", "table[-][b]"]],
    [
      "**Three designs:**\n| a | b |\n|---|---|\n| 1 | 2 |",
      ["p:<b>Three designs:</b>", "table[-,-][a|b][1|2]"],
    ],
    ["One\ntwo | not a table\nthree", ["p:One\ntwo | not a table\nthree"]],
    ["| a | b |\n|---|---|", ["table[-,-][a|b]"]],
    // Task lists.
    [
      "- [ ] todo\n- [x] done\n- [X] also\n- [y] no\n- [x]no",
      ["ul[[ ]todo|[x]done|[x]also|[y] no|[x]no]"],
    ],
    ["- [x]\n  - [ ] nested", ["ul[[x]ul[[ ]nested]]"]],
    ["<div>\n<script>alert(1)</script>\n</div>", ["p:<div>\n<script>alert(1)</script>\n</div>"]],
  ])("%j", (source, expected) => {
    expect(blocks(source)).toEqual(expected);
  });

  it("reads an unclosed fence as code so far, at every length of a streamed message", () => {
    const message = "Here is the fix:\n\n```rust\nfn main() {\n    run();\n}\n```\n\nDone.";
    expect(blocks("Here is the fix:\n\n```rust\nfn main() {")).toEqual([
      "p:Here is the fix:",
      "code(rust)…:fn main() {",
    ]);
    expect(blocks("Text\n\n```")).toEqual(["p:Text", "code()…:"]);
    expect(blocks(message)).toEqual([
      "p:Here is the fix:",
      "code(rust):fn main() {\n    run();\n}",
      "p:Done.",
    ]);
    for (let length = 0; length <= message.length; length += 1) {
      const read = blocks(message.slice(0, length));
      // Once the fence opened, nothing after it reads as prose until it closes.
      const code = read.find((one) => one.startsWith("code"));
      if (length >= message.indexOf("fn main")) expect(code, String(length)).toBeDefined();
      if (code?.includes("…")) expect(read.at(-1)).toBe(code);
    }
  });

  it("reads every prefix of a message that uses everything, without throwing", () => {
    const message = [
      "# Plan",
      "",
      'I\'ll **change** `main.rs` and _then_ run the [tests](https://example.com/ci "CI").',
      "",
      "1. Edit <https://example.com/a>",
      "   - nested *item*",
      "2. Run",
      "",
      "```sh",
      "cargo test -- --nocapture",
      "```",
      "",
      "---",
      "",
      "Done &amp; dusted: https://example.com/done.",
    ].join("\n");
    for (let length = 0; length <= message.length; length += 1) {
      expect(() => parseMarkdown(message.slice(0, length))).not.toThrow();
    }
    expect(blocks(message)).toEqual([
      "h1:Plan",
      "p:I'll <b>change</b> <c>main.rs</c> and <i>then</i> run the <a https://example.com/ci>tests</a>.",
      "ol1[Edit <a https://example.com/a>https://example.com/a</a>ul[nested <i>item</i>]|Run]",
      "code(sh):cargo test -- --nocapture",
      "hr",
      "p:Done & dusted: <a https://example.com/done>https://example.com/done</a>.",
    ]);
  });

  it("keeps the blocks that read the same, so a streamed message redraws only its end", () => {
    const first = parseMarkdown("Intro.\n\n- one\n\nTail so");
    const second = reuseBlocks(first, parseMarkdown("Intro.\n\n- one\n\nTail so far"));
    expect(second[0]).toBe(first[0]);
    expect(second[1]).toBe(first[1]);
    expect(second[2]).not.toBe(first[2]);
    expect(block(second[2])).toBe("p:Tail so far");
    // Same text at another place is another block.
    const moved = reuseBlocks(first, parseMarkdown("New.\n\nIntro."));
    expect(moved[1]).not.toBe(first[0]);
    expect(reuseBlocks(undefined, first)).toBe(first);
  });

  it("limits how deep lists nest", () => {
    const stairs = Array.from({ length: 40 }, (_, step) => `${"  ".repeat(step)}- step ${step}`);
    const depth = (list: ListBlock): number =>
      1 + Math.max(0, ...list.items.flatMap((item) => item.lists.map(depth)));
    const [list] = parseMarkdown(stairs.join("\n"));
    expect(list.kind === "list" && depth(list)).toBe(6);
    expect(block(list)).toContain("step 39");
  });
});

describe("Markdown a person typed", () => {
  it.each([
    ["see ```HERE``` please", ["p:see <c>HERE</c> please"]],
    ["```some text\nmore text```", ["code():some text\nmore text"]],
    ["```some text\nmore text\n```", ["code():some text\nmore text"]],
    ["fix ```a();\nb();``` please", ["p:fix ", "code():a();\nb();", "p:please"]],
    ["fix ```rust\na();\n```\nplease", ["p:fix ", "code(rust):a();", "p:please"]],
    ["fix ```yes\nno```", ["p:fix ", "code():yes\nno"]],
    ["```a\nb``` and ```c d\ne```", ["code():a\nb", "p:and ", "code():c d\ne"]],
    ["```a b\r\nc```", ["code():a b\nc"]],
    ["```console\n$ ls\n```", ["code(console):$ ls"]],
    ["  ```\n  in\n    deeper\n  ```", ["code():in\n  deeper"]],
    ["> ```\n> quoted\n> ```", ["q(code():quoted)"]],
    ["````\n```\ninner\n```\n````", ["code():```\ninner\n```"]],
    ["type ``` first\n\n```js\n1\n```", ["p:type ``` first", "code(js):1"]],
    ["never ```closed\nhere", ["p:never ```closed\nhere"]],
    ["```never closed\nhere", ["code()…:never closed\nhere"]],
    ["fix ```foo();\nbar();\n```", ["p:fix ", "code():foo();\nbar();"]],
    ["```foo();\nbar();\n```", ["code():foo();\nbar();"]],
    ['```js\ns = "```";\nrun();\n```\nafter', ['code(js):s = "```";\nrun();', "p:after"]],
    ["```HERE\nmore``` then\n```\n1\n```", ["code():HERE\nmore", "p:then", "code():1"]],
    ["~~~~\nsee ```a b\nc```\n~~~~", ["code():see ```a b\nc```"]],
    ["```first line\nsecond```after", ["code():first line\nsecond", "p:after"]],
    ["> try ```first line\n> second```\nend", ["q(p:try ;code():first line\nsecond)", "p:end"]],
    ["fix ```cat file.js\nnpm start```", ["p:fix ", "code():cat file.js\nnpm start"]],
    ["```cat file.js\nnpm start\n```", ["code():cat file.js\nnpm start"]],
    ["```run.sh\nnpm start```", ["code():run.sh\nnpm start"]],
    ["```text\nshow ```foo``` here\n```\nafter", ["code(text):show ```foo``` here", "p:after"]],
    ["- ```js\n  1\n  ```\nend", ["ul[]", "code(js):  1", "p:end"]],
  ])("reads %j", (source, expected) => {
    expect(parseMarkdown(looseFences(source)).map(block)).toEqual(expected);
  });

  it.each([
    ["one long paste", `\`\`\`${"x y\n".repeat(300_000)}\`\`\``],
    ["pairs on one line", "```x``` ".repeat(100_000)],
    ["openings on one line", "```a ".repeat(100_001)],
    ["openings on many lines", "a ```b\n```js\n".repeat(50_000)],
    ["languages never closed", "```js\nx\n".repeat(50_000)],
    ["quotes in quotes", `${">".repeat(100_000)} \`\`\`a\n`.repeat(2)],
  ])("reads %s without stalling", (_name, source) => {
    const start = performance.now();
    looseFences(source);
    expect(performance.now() - start).toBeLessThan(1_000);
  });
});

describe("hostile and very long input", () => {
  const LONG = 100_000;
  it.each([
    ["one long word", "a".repeat(LONG)],
    ["openers that never close", "*a ".repeat(LONG / 3)],
    ["underscores that never close", "_a ".repeat(LONG / 3)],
    ["bold that never closes", "**a ".repeat(LONG / 4)],
    ["stars only", "*".repeat(LONG)],
    ["backticks only", "`".repeat(LONG)],
    [
      "backtick runs of every length",
      Array.from({ length: 400 }, (_, n) => "`".repeat(n + 1)).join("a"),
    ],
    ["brackets that never close", "[".repeat(LONG)],
    ["brackets closed at the very end", `${"[".repeat(LONG)}]`],
    ["links without an end", "[a](".repeat(LONG / 4)],
    ["links without an end, then one", `${"[a](".repeat(LONG / 4)})`],
    ["links with nested parentheses", "[a]((".repeat(LONG / 5)],
    ["angle brackets", "<http".repeat(LONG / 5)],
    ["addresses end to end", "http://".repeat(LONG / 7)],
    ["entities", "&#x26;&amp;&".repeat(LONG / 12)],
    ["a heading of spaces", `# ${" ".repeat(LONG)}x`],
    ["a rule that is not one", `${"- ".repeat(LONG / 2)}x`],
    ["a list item of spaces", `-${" ".repeat(LONG)}x`],
    ["nested emphasis", `${"*a _b ".repeat(LONG / 12)}${" b_ a*".repeat(LONG / 12)}`],
    ["escapes", "\\*".repeat(LONG / 2)],
    ["many short lines", "- a\n".repeat(LONG / 4)],
    ["many fences", "```\n".repeat(LONG / 4)],
    ["a script on one line", `<script>${"alert(1);".repeat(LONG / 9)}</script>`],
  ])("reads %s quickly and loses nothing", (_name, source) => {
    const started = performance.now();
    const read = parseMarkdown(source);
    const elapsed = performance.now() - started;
    // Linear work takes a few milliseconds here; a quadratic scan would take seconds.
    expect(elapsed).toBeLessThan(1000);
    expect(read.length).toBeGreaterThan(0);
    expect(() => JSON.stringify(read)).not.toThrow();
  });
});
