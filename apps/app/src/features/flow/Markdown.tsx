// A chat or document text, read as Markdown (the parser shared with the old app: nothing in it is ever
// HTML), with fenced code in the GapStyle colours of the editor and the diff.
import { languageOfFence } from "@calin/client/languages";
import {
  parseMarkdown,
  reuseBlocks,
  type Block,
  type Inline,
  type ListBlock,
  type TableBlock,
} from "@calin/client/markdown";
import type { Language } from "@codemirror/language";
import { Dynamic, type JSX } from "@solidjs/web";
import {
  createContext,
  createEffect,
  createMemo,
  createSignal,
  For,
  Show,
  useContext,
} from "solid-js";
import { codePath, linkPaths } from "../../model/externalEditor";
import { CopyButton } from "../../ui/CopyButton";
import { PathLink } from "../details/PathLink";
import { PathIndexContext } from "./pathIndex";
import { highlightLines } from "../editor/code";

const CODE_LOOK = "rounded-small bg-panel px-1 font-code text-mono text-code-default";

/** Plain text, with the files of the session's listing that it names as editor links. */
function Text(props: { text: string }) {
  const index = useContext(PathIndexContext);
  return (
    <For each={index === null ? [{ text: props.text }] : linkPaths(props.text, index())}>
      {(part) =>
        "target" in part ? <PathLink target={part.target}>{part.text}</PathLink> : part.text
      }
    </For>
  );
}

function Code(props: { text: string }) {
  const index = useContext(PathIndexContext);
  const target = () => (index === null ? undefined : codePath(props.text, index()));
  return (
    <Show when={target()} fallback={<code class={CODE_LOOK}>{props.text}</code>}>
      {(found) => (
        <PathLink target={found()}>
          <code class={CODE_LOOK}>{props.text}</code>
        </PathLink>
      )}
    </Show>
  );
}

export const MarkupContext = createContext<(match: RegExpExecArray) => JSX.Element>(
  (match) => match[0],
);

export function inlines(nodes: readonly Inline[]): JSX.Element {
  return (
    <For each={nodes}>
      {(node) => {
        switch (node.kind) {
          case "markup":
            return useContext(MarkupContext)(node.match);
          case "text":
            return <Text text={node.text} />;
          case "code":
            return <Code text={node.text} />;
          case "strong":
            return <strong class="font-semibold">{inlines(node.children)}</strong>;
          case "em":
            return <em>{inlines(node.children)}</em>;
          case "link":
            return (
              <a href={node.href} target="_blank" rel="noopener noreferrer" class="text-accent">
                {inlines(node.children)}
              </a>
            );
        }
      }}
    </For>
  );
}

function List(props: { block: ListBlock }) {
  const items = () => (
    <For each={props.block.items}>
      {(item) => (
        <li class={item.checked === undefined ? undefined : "list-none"}>
          <Show when={item.checked !== undefined}>
            <input
              type="checkbox"
              checked={item.checked}
              disabled
              aria-label={item.checked === true ? "Done" : "Not done"}
              class="mr-2 -ml-6 align-middle accent-accent"
            />
          </Show>
          {inlines(item.content)}
          <For each={item.lists}>{(inner) => <List block={inner} />}</For>
        </li>
      )}
    </For>
  );
  return (
    <Show when={props.block.ordered} fallback={<ul class="m-0 list-disc pl-6">{items()}</ul>}>
      <ol start={props.block.start} class="m-0 list-decimal pl-6">
        {items()}
      </ol>
    </Show>
  );
}

const ALIGN: Record<"left" | "center" | "right", string> = {
  left: "text-left",
  center: "text-center",
  right: "text-right",
};

function Table(props: { block: TableBlock }) {
  const align = (column: number): string => ALIGN[props.block.align[column] ?? "left"];
  return (
    <div class="overflow-x-auto rounded-box border border-line">
      <table class="m-0 w-full border-collapse text-small whitespace-normal">
        <thead>
          <tr>
            <For each={props.block.header}>
              {(cell, column) => (
                <th class={["bg-panel px-3 py-1 font-semibold", align(column())]}>
                  {inlines(cell)}
                </th>
              )}
            </For>
          </tr>
        </thead>
        <tbody>
          <For each={props.block.rows}>
            {(row) => (
              <tr class="border-t border-line">
                <For each={row}>
                  {(cell, column) => (
                    <td class={["px-3 py-1", align(column())]}>{inlines(cell)}</td>
                  )}
                </For>
              </tr>
            )}
          </For>
        </tbody>
      </table>
    </div>
  );
}

/** A fenced block: its lines coloured once its grammar has loaded, plain until then. */
export function CodeBlock(props: { text: string; lang: string }) {
  const [language, setLanguage] = createSignal<Language | undefined>();
  createEffect(
    () => props.lang,
    (lang) => {
      let current = true;
      // The grammars need CodeMirror: loaded with the first block that names a known language,
      // so the app starts without it.
      const id = languageOfFence(lang);
      void (
        id === undefined
          ? Promise.resolve(undefined)
          : import("../editor/languages").then((m) => m.loadLanguageId(id))
      ).then((loaded) => {
        if (current) setLanguage(() => loaded);
      });
      return () => {
        current = false;
      };
    },
  );
  const lines = createMemo(() => highlightLines(props.text, language()));
  return (
    <div class="flex flex-col gap-1">
      {/* No diagram library: a Mermaid block shows its source, and says so. */}
      <Show when={props.lang.toLowerCase() === "mermaid"}>
        <span class="text-small text-muted">Mermaid diagram (source)</span>
      </Show>
      <div class="flex items-start rounded-box border border-line bg-panel">
        <pre
          tabindex="0"
          aria-label={props.lang === "" ? "Code" : `Code, ${props.lang}`}
          class="m-0 min-w-0 flex-1 overflow-x-auto px-4 py-3 font-code text-mono text-code-default"
        >
          <code class="block w-max">
            <For each={lines()}>
              {(line) => (
                <span class="block min-h-5">
                  <For each={line}>{(token) => <span class={token.class}>{token.text}</span>}</For>
                </span>
              )}
            </For>
          </code>
        </pre>
        <CopyButton text={props.text} label="Copy code" class="desk:mt-2 desk:mr-2" />
      </div>
    </div>
  );
}

/**
 * How the text is laid out. `message`: an agent's chat message, compact, whose headings are bold
 * lines. `document`: a text someone wrote to be read as a page (a GitHub description or
 * comment), with real headings sized and underlined as GitHub draws them.
 */
export type MarkdownLook = "message" | "document";

/** A document's headings by level: the first two are larger and underlined. */
const DOCUMENT_HEADING = [
  "m-0 mt-2 border-b border-line pb-1 text-[1.5em] leading-tight font-semibold",
  "m-0 mt-2 border-b border-line pb-1 text-[1.25em] leading-tight font-semibold",
  "m-0 mt-1 text-[1.1em] font-semibold",
  "m-0 font-semibold",
];

export function blockElement(block: Block, look: MarkdownLook): JSX.Element {
  switch (block.kind) {
    case "paragraph":
      return <p class="m-0">{inlines(block.content)}</p>;
    case "heading":
      if (look === "document") {
        // One level down: the page's own title is its first heading.
        return (
          <Dynamic
            component={`h${Math.min(block.level + 1, 6)}`}
            class={DOCUMENT_HEADING[Math.min(block.level, DOCUMENT_HEADING.length) - 1]}
          >
            {inlines(block.content)}
          </Dynamic>
        );
      }
      // A message is not part of the page's outline: a bold line, larger for the first levels.
      return (
        <p class={["m-0 font-semibold", block.level <= 2 ? "text-title" : undefined]}>
          {inlines(block.content)}
        </p>
      );
    case "code":
      return <CodeBlock text={block.text} lang={block.lang} />;
    case "rule":
      return <hr class="m-0 border-line" />;
    case "list":
      return <List block={block} />;
    case "table":
      return <Table block={block} />;
    case "quote":
      return (
        <blockquote class="m-0 flex flex-col gap-2 border-l-4 border-line pl-3 text-muted">
          <For each={block.blocks}>{(inner) => blockElement(inner, look)}</For>
        </blockquote>
      );
  }
}

/** A text as Markdown; `streaming` while it is still being written. */
export function Markdown(props: { text: string; streaming?: boolean; look?: MarkdownLook }) {
  const blocks = createMemo<Block[]>((previous) =>
    reuseBlocks(previous, parseMarkdown(props.text)),
  );
  const look = () => props.look ?? "message";
  return (
    <div
      class={[
        "flex min-w-0 flex-col break-words whitespace-pre-wrap",
        look() === "document" ? "gap-3" : "gap-2",
      ]}
      aria-busy={props.streaming === true ? "true" : undefined}
    >
      <For each={blocks()}>{(block) => blockElement(block, look())}</For>
    </div>
  );
}
