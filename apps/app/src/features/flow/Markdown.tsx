// An agent's text, read as Markdown (the parser shared with the old app: nothing in it is ever
// HTML), with fenced code in the GapStyle colours of the editor and the diff.
import { languageOfFence } from "@calin/client/languages";
import {
  parseMarkdown,
  reuseBlocks,
  type Block,
  type Inline,
  type ListBlock,
} from "@calin/client/markdown";
import type { Language } from "@codemirror/language";
import type { JSX } from "@solidjs/web";
import { createEffect, createMemo, createSignal, For, Show } from "solid-js";
import { highlightLines } from "../editor/code";
import { loadLanguageId } from "../editor/languages";

function inlines(nodes: readonly Inline[]): JSX.Element {
  return (
    <For each={nodes}>
      {(node) => {
        switch (node.kind) {
          case "text":
            return node.text;
          case "code":
            return (
              <code class="rounded-small bg-panel px-1 font-code text-mono text-code-default">
                {node.text}
              </code>
            );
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
        <li>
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

/** A fenced block: its lines coloured once its grammar has loaded, plain until then. */
export function CodeBlock(props: { text: string; lang: string }) {
  const [language, setLanguage] = createSignal<Language | undefined>();
  createEffect(
    () => props.lang,
    (lang) => {
      let current = true;
      void loadLanguageId(languageOfFence(lang)).then((loaded) => {
        if (current) setLanguage(() => loaded);
      });
      return () => {
        current = false;
      };
    },
  );
  const lines = createMemo(() => highlightLines(props.text, language()));
  return (
    <pre
      tabindex="0"
      aria-label={props.lang === "" ? "Code" : `Code, ${props.lang}`}
      class="m-0 overflow-x-auto rounded-box border border-line bg-panel px-4 py-3 font-code text-mono text-code-default"
    >
      <code>
        <For each={lines()}>
          {(line) => (
            <span class="block min-h-5">
              <For each={line}>{(token) => <span class={token.class}>{token.text}</span>}</For>
            </span>
          )}
        </For>
      </code>
    </pre>
  );
}

function blockElement(block: Block): JSX.Element {
  switch (block.kind) {
    case "paragraph":
      return <p class="m-0">{inlines(block.content)}</p>;
    case "heading":
      // A bold line: a message is not part of the page's outline.
      return <p class="m-0 font-semibold">{inlines(block.content)}</p>;
    case "code":
      return <CodeBlock text={block.text} lang={block.lang} />;
    case "rule":
      return <hr class="m-0 border-line" />;
    case "list":
      return <List block={block} />;
  }
}

/** An agent's message as Markdown; `streaming` while it is still being written. */
export function Markdown(props: { text: string; streaming?: boolean }) {
  const blocks = createMemo<Block[]>((previous) =>
    reuseBlocks(previous, parseMarkdown(props.text)),
  );
  return (
    <div
      class="flex min-w-0 flex-col gap-2 break-words whitespace-pre-wrap"
      aria-busy={props.streaming === true ? "true" : undefined}
    >
      <For each={blocks()}>{(block) => blockElement(block)}</For>
    </div>
  );
}
