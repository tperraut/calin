import { createSignal, For, Show } from "solid-js";
import { Button } from "../../ui/Button";
import type { CodeToken } from "../editor/code";
import { anchorOf, type DiffLine, type DiffRow, type LineAnchor } from "./lineDiff";
import type { LineComment } from "./review";

export type DiffLinesProps = {
  rows: readonly DiffRow[];
  old: readonly CodeToken[][];
  new: readonly CodeToken[][];
  /** This file's comments. */
  comments?: readonly LineComment[];
  /** The line whose comment box is open. */
  editing?: LineAnchor | undefined;
  /** The phone's narrow column: no line numbers, a narrower indent. */
  compact: boolean;
  /**
   * Picks a line to comment on it. Without it the lines are plain text to read (the pull
   * request's diff), and the comment props below do nothing.
   */
  onPick?: (line: DiffLine) => void;
  onSave?: (line: DiffLine, text: string) => void;
  onCancel?: () => void;
  onDelete?: (comment: LineComment) => void;
};

const SIGN = { same: " ", added: "+", removed: "−" } as const;

const sameAnchor = (a: LineAnchor | undefined, b: LineAnchor): boolean =>
  a !== undefined && a.side === b.side && a.line === b.line;

/** The lines of one file's diff: each can be picked to comment on it; its comments show under it. */
export function DiffLines(props: DiffLinesProps) {
  const [opened, setOpened] = createSignal<ReadonlySet<number>>(new Set());
  const tokensOf = (line: DiffLine): readonly CodeToken[] =>
    (line.kind === "removed" ? props.old[line.old - 1] : props.new[line.new - 1]) ?? [
      { text: line.text, class: "" },
    ];
  const indent = () => (props.compact ? "ml-7 mr-3" : "ml-16 mr-4");

  const Line = (line: DiffLine) => {
    const anchor = anchorOf(line);
    const comments = () =>
      (props.comments ?? []).filter((c) => c.side === anchor.side && c.line === anchor.line);
    const own = () => comments().find((c) => c.sentTo === undefined);
    const classes = () => [
      "group flex w-full items-start gap-2 px-4 text-left font-code text-mono leading-5 text-code-default",
      {
        "bg-diff-added-bg": line.kind === "added",
        "bg-diff-removed-bg": line.kind === "removed",
        "px-3": props.compact,
      },
    ];
    const content = () => (
      <>
        <Show when={!props.compact}>
          <span class="w-8 flex-none text-right text-muted">
            {line.kind === "removed" ? "" : line.new}
          </span>
        </Show>
        <span
          class={[
            "w-2 flex-none",
            line.kind === "added"
              ? "text-diff-added"
              : line.kind === "removed"
                ? "text-diff-removed"
                : "text-muted",
          ]}
        >
          {SIGN[line.kind]}
        </span>
        <span class="min-w-0 flex-1 break-all whitespace-pre-wrap">
          <For each={tokensOf(line)}>
            {(token) => <span class={token.class}>{token.text}</span>}
          </For>
        </span>
      </>
    );
    return (
      <>
        <Show when={props.onPick} fallback={<div class={classes()}>{content()}</div>}>
          {(pick) => (
            <button
              type="button"
              class={[
                classes(),
                "hover:outline hover:outline-1 hover:-outline-offset-1 hover:outline-line",
              ]}
              onClick={() => pick()(line)}
            >
              {content()}
              <Show when={!props.compact}>
                <span class="invisible flex-none font-ui text-label text-accent group-hover:visible">
                  + comment
                </span>
              </Show>
            </button>
          )}
        </Show>
        <For each={comments()}>
          {(comment) => (
            <Show when={!(sameAnchor(props.editing, anchor) && comment.sentTo === undefined)}>
              <div
                class={[
                  "mt-1 mb-2 rounded-box border border-accent bg-card px-4 py-3 text-body",
                  indent(),
                ]}
              >
                <div class="mb-1 text-label font-medium text-accent">
                  {comment.sentTo === undefined
                    ? "You · not sent yet"
                    : `You · sent to ${comment.sentTo}`}
                </div>
                <div class="whitespace-pre-wrap">{comment.text}</div>
              </div>
            </Show>
          )}
        </For>
        <Show when={sameAnchor(props.editing, anchor)}>
          <CommentBox
            class={indent()}
            initial={own()?.text ?? ""}
            onSave={(text) => props.onSave?.(line, text)}
            onCancel={() => props.onCancel?.()}
            onDelete={() => {
              const comment = own();
              if (comment !== undefined) props.onDelete?.(comment);
            }}
            canDelete={own() !== undefined}
          />
        </Show>
      </>
    );
  };

  // Rows are plain values (a keyed list): a line or a gap never turns into the other.
  const Gap = (lines: DiffLine[], at: () => number) => (
    <Show
      when={opened().has(at())}
      fallback={
        <button
          type="button"
          class="flex min-h-11 w-full items-center px-4 font-ui text-small text-muted hover:bg-card hover:text-text desk:min-h-8"
          onClick={() => setOpened((now) => new Set(now).add(at()))}
        >
          {gapLabel(lines.length)}
        </button>
      }
    >
      <For each={lines}>{(line) => Line(line)}</For>
    </Show>
  );

  return (
    <For each={props.rows}>
      {(row, at) => (row.kind === "line" ? Line(row.line) : Gap(row.lines, at))}
    </For>
  );
}

const gapLabel = (count: number): string =>
  count === 1 ? "Show 1 unchanged line" : `Show ${count} unchanged lines`;

/** The small box to write the comment of one line. */
function CommentBox(props: {
  class: string;
  initial: string;
  canDelete: boolean;
  onSave: (text: string) => void;
  onCancel: () => void;
  onDelete: () => void;
}) {
  const [draft, setDraft] = createSignal(() => props.initial);
  const save = () => {
    const text = draft().trim();
    if (text !== "") props.onSave(text);
  };
  return (
    <div
      class={[
        "mt-1 mb-2 flex flex-col gap-2 rounded-box border border-line bg-card px-3 py-2",
        props.class,
      ]}
    >
      <textarea
        aria-label="Comment on this line"
        placeholder="Comment on this line"
        rows={2}
        value={draft()}
        ref={(element) => queueMicrotask(() => element.focus())}
        onInput={(event) => setDraft(event.currentTarget.value)}
        onKeyDown={(event) => {
          if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) save();
          if (event.key === "Escape") props.onCancel();
        }}
        class="w-full resize-none border-0 bg-transparent font-ui text-body text-text outline-none"
      />
      <div class="flex flex-wrap justify-end gap-2">
        <Show when={props.canDelete}>
          <Button size="small" onClick={() => props.onDelete()}>
            Delete
          </Button>
        </Show>
        <Button size="small" onClick={() => props.onCancel()}>
          Cancel
        </Button>
        <Button size="small" variant="primary" disabled={draft().trim() === ""} onClick={save}>
          {props.canDelete ? "Save comment" : "Add comment"}
        </Button>
      </div>
    </div>
  );
}
