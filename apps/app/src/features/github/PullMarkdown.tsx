import { matchesOutsideCode, parseInline, parseMarkdown, type Block } from "@calin/client/markdown";
import type { JSX } from "@solidjs/web";
import { createMemo, For } from "solid-js";
import { blockElement, inlines, MarkupContext } from "../flow/Markdown";
import { attribute } from "./model";
import { PullImage } from "./PullImage";

type Fold = { kind: "fold"; summary: string; content: Part[]; open: boolean };
type Part = Block | Fold;

function fold(attrs: string, summary: string, content: Part[]): Fold {
  return { kind: "fold", summary, content, open: /\sopen(?:\s|=|$)/i.test(attrs) };
}

function* sections(text: string, patterns: readonly RegExp[]) {
  let start = 0;
  for (const match of matchesOutsideCode(text, patterns)) {
    if (!match.groups) continue;
    if (start < match.index) yield text.slice(start, match.index);
    yield { fields: match.groups };
    start = match.index + match[0].length;
  }
  if (start < text.length) yield text.slice(start);
}

const folding = [
  /<details\b(?<attrs>[^<>]*)>\s*<summary\b[^<>]*>(?<summary>[\s\S]{0,2048}?)<\/summary>/,
  /<\/details>/,
];

function withoutComments(text: string) {
  if (!text.includes("<!--") || !text.includes("-->")) return text;
  const kept: string[] = [];
  let start = 0;
  let cursor = 0;
  for (const block of parseMarkdown(text)) {
    const offset = text.indexOf(block.raw, cursor);
    cursor = offset + block.raw.length;
    if (block.kind === "code" || cursor <= start) continue;
    for (const match of matchesOutsideCode(block.raw, [/<!--/])) {
      const open = offset + match.index;
      if (open < start) continue;
      const close = text.indexOf("-->", open + 4);
      if (close === -1) return kept.join("") + text.slice(start);
      kept.push(text.slice(start, open));
      start = close + 3;
    }
  }
  return kept.join("") + text.slice(start);
}

function parts(blocks: Block[]): Part[] {
  const root: Part[] = [];
  const stack = [root];
  for (let index = 0; index < blocks.length; index++) {
    const block = blocks[index];
    if (block.kind !== "paragraph" || !/<\/?details\b/i.test(block.raw)) {
      stack[0].push(block);
      continue;
    }
    let raw = block.raw;
    const next = blocks[index + 1];
    if (
      /<details\b[^<>]*>\s*$/i.test(raw) &&
      next?.kind === "paragraph" &&
      /^\s*<summary\b/i.test(next.raw)
    ) {
      raw += "\n\n" + next.raw;
      index++;
    }
    for (const section of sections(raw, folding)) {
      if (typeof section === "string") {
        stack[0].push(...parseMarkdown(section, 0, reader));
      } else if (section.fields.summary === undefined) {
        if (stack.length > 1) stack.shift();
      } else if (stack.length < 8) {
        const content: Part[] = [];
        stack[0].push(fold(section.fields.attrs, section.fields.summary, content));
        stack.unshift(content);
      }
    }
  }
  return root;
}

const inline = new RegExp(
  [
    /<details\b(?<attrs>[^<>]*)>\s*<summary\b[^<>]*>(?<summary>[^<\n]{0,2048})<\/summary>(?<content>[^<\n]{0,2048})<\/details>/,
    /<(?<name>b|sub|code)\b[^<>]*>(?<body>[^<]*)<\/\k<name>>/,
    /<br\s*\/?>/,
    /(?:<a\b[^<>]*>\s*)?(?:<picture>\s*(?:<source\b[^<>]*>\s*)*)?<img\b[^<>]*>(?:\s*<\/picture>)?(?:\s*<\/a>)?/,
    /\[!\[(?<badge>[^\][\n]*)\]\((?<image>[^\s)[]{1,2048})\)\]\((?<link>[^\s)[]{1,2048})\)/,
    /!\[(?<alt>[^\][\n]*)\]\((?<src>[^\s)[]{1,2048})(?:\s+"[^"]*")?\)/,
  ]
    .map((pattern) => pattern.source)
    .join("|"),
  "iy",
);

const richInline = (text: string) => parseInline(text, 0, false, inline);
const reader = {
  inline: richInline,
  startsBlock: (line: string) => /^\s*<\/?details\b/i.test(line),
};

function decode(text: string): string {
  return text.replace(/&(?:\w+|#\w+);/g, (entity) => {
    const [node] = parseInline(entity);
    return node.kind === "text" ? node.text : entity;
  });
}

function picture(tag: string) {
  const img = /<img\b[^<>]*>/i.exec(tag)?.[0] ?? "";
  const source = [...tag.matchAll(/<source\b[^<>]*>/gi)].find(
    ([value]) => attribute(value, "media") === "(prefers-color-scheme: dark)",
  );
  const link = /^<a\b[^<>]*>/i.exec(tag)?.[0];
  return (
    <PullImage
      src={attribute(img, "src") ?? ""}
      alt={decode(attribute(img, "alt") ?? "")}
      dark={source && attribute(source[0], "srcset")}
      link={link && attribute(link, "href")}
    />
  );
}

function markup(match: RegExpExecArray): JSX.Element {
  const { name, body, alt, src, badge, image, link } = match.groups ?? {};
  if (match.groups?.summary !== undefined) {
    const { attrs, summary, content } = match.groups;
    return partElement(fold(attrs, summary, parseMarkdown(content, 0, reader)));
  }
  switch (name?.toLowerCase()) {
    case "code":
      return inlines([{ kind: "code", text: decode(body) }]);
    case "b":
      return <b class="font-semibold">{inlines(parseInline(body))}</b>;
    case "sub":
      return <sub>{inlines(parseInline(body))}</sub>;
    default:
      if (image) return <PullImage src={image} alt={badge} link={link} />;
      if (src) return <PullImage src={src} alt={alt} />;
      return /^<br/i.test(match[0]) ? <br /> : picture(match[0]);
  }
}

function partElement(part: Part): JSX.Element {
  if (part.kind === "fold") {
    return (
      <details open={part.open}>
        <summary class="min-h-11 cursor-pointer desk:min-h-0">
          {inlines(richInline(part.summary))}
        </summary>
        <div class="mt-3 flex min-w-0 flex-col gap-3">
          <For each={part.content}>{partElement}</For>
        </div>
      </details>
    );
  }
  if (part.kind === "quote") {
    return (
      <blockquote class="m-0 flex flex-col gap-2 border-l-4 border-line pl-3 text-muted">
        <For each={parts(part.blocks)}>{partElement}</For>
      </blockquote>
    );
  }
  return blockElement(part, "document");
}

export function PullMarkdown(props: { text: string }) {
  const text = createMemo(() => props.text);
  const content = createMemo(() =>
    parts(parseMarkdown(withoutComments(text().replace(/\r\n?/g, "\n")), 0, reader)),
  );
  return (
    <div class="flex min-w-0 flex-col gap-3 wrap-anywhere whitespace-pre-wrap">
      <MarkupContext value={markup}>
        <For each={content()}>{partElement}</For>
      </MarkupContext>
    </div>
  );
}
