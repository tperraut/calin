import { parseInline, parseMarkdown, type Block } from "@calin/client/markdown";
import type { JSX } from "@solidjs/web";
import { createMemo, For } from "solid-js";
import { blockElement, inlines } from "../flow/Markdown";
import { attribute } from "./model";
import { PullImage } from "./PullImage";

type Fold = { kind: "fold"; summary: string; content: Part[]; open: boolean };
type Part = Block | Fold;

const codeSpan = /(?<!`)(?<ticks>`+)(?!`)[^`]*\k<ticks>(?!`)/;
const outsideCode = (...patterns: RegExp[]) =>
  new RegExp([codeSpan, ...patterns].map((pattern) => pattern.source).join("|"), "gi");

function* sections(text: string, pattern: RegExp) {
  let start = 0;
  for (const match of text.matchAll(pattern)) {
    if (!match.groups || match.groups.ticks) continue;
    if (start < match.index) yield text.slice(start, match.index);
    yield { tag: match[0], fields: match.groups };
    start = match.index + match[0].length;
  }
  if (start < text.length) yield text.slice(start);
}

const folding = outsideCode(
  /<details\b(?<attrs>[^<>]*)>\s*<summary\b[^<>]*>(?<summary>[\s\S]{0,2048}?)<\/summary>/,
  /<\/details>/,
);
const comments = outsideCode(/<!--(?:[^-]|-(?!->))*-->/);

function parts(text: string): Part[] {
  const root: Part[] = [];
  const stack = [root];
  for (const block of parseMarkdown(text)) {
    if (block.kind === "code" || !/<!--|<\/?details\b/i.test(block.raw)) {
      stack[0].push(block);
      continue;
    }
    const raw = block.raw.replace(comments, (value) => (value.startsWith("<!--") ? "" : value));
    for (const section of sections(raw, folding)) {
      if (typeof section === "string") {
        stack[0].push(...parseMarkdown(section));
      } else if (section.fields.summary === undefined) {
        if (stack.length > 1) stack.shift();
      } else if (stack.length < 8) {
        const content: Part[] = [];
        stack[0].push({
          kind: "fold",
          summary: section.fields.summary,
          open: /\sopen(?:\s|=|$)/i.test(section.fields.attrs),
          content,
        });
        stack.unshift(content);
      }
    }
  }
  return root;
}

const inline = outsideCode(
  /<(?<name>b|sub|code)\b[^<>]*>(?<body>[^<]*)<\/\k<name>>/,
  /<br\s*\/?>/,
  /(?:<a\b[^<>]*>\s*)?(?:<picture>\s*(?:<source\b[^<>]*>\s*)*)?<img\b[^<>]*>(?:\s*<\/picture>)?(?:\s*<\/a>)?/,
  /!\[(?<alt>[^\][\n]*)\]\((?<src>[^\s)]+)(?:\s+"[^"]*")?\)/,
);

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

function richText(text: string): JSX.Element {
  return Array.from(sections(text, inline), (section) => {
    if (typeof section === "string") return inlines(parseInline(section));
    const { name, body, alt, src } = section.fields;
    switch (name?.toLowerCase()) {
      case "code":
        return inlines([{ kind: "code", text: decode(body) }]);
      case "b":
        return <b class="font-semibold">{inlines(parseInline(body))}</b>;
      case "sub":
        return <sub>{inlines(parseInline(body))}</sub>;
      default:
        if (src) return <PullImage src={src} alt={alt} />;
        return /^<br/i.test(section.tag) ? <br /> : picture(section.tag);
    }
  });
}

function partElement(part: Part): JSX.Element {
  if (part.kind === "fold") {
    return (
      <details open={part.open}>
        <summary class="min-h-11 cursor-pointer desk:min-h-0">{richText(part.summary)}</summary>
        <div class="mt-3 flex min-w-0 flex-col gap-3">
          <For each={part.content}>{partElement}</For>
        </div>
      </details>
    );
  }
  if (part.kind === "paragraph" && /<|!\[/.test(part.raw))
    return <p class="m-0">{richText(part.raw)}</p>;
  return blockElement(part, "document");
}

export function PullMarkdown(props: { text: string }) {
  const content = createMemo(() => parts(props.text));
  return (
    <div class="flex min-w-0 flex-col gap-3 wrap-anywhere whitespace-pre-wrap">
      <For each={content()}>{partElement}</For>
    </div>
  );
}
