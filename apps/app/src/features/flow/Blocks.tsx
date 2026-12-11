// The blocks of a conversation as a person reads them: messages in cards, each run of tool
// calls folded to one line that opens to the calls, each call to its result.
import type { AgentMessage } from "@calin/client/gen/AgentMessage";
import type { InputWait } from "@calin/client/gen/InputWait";
import { counted } from "@calin/client/words";
import type { JSX } from "@solidjs/web";
import { Dynamic } from "@solidjs/web";
import { createSignal, For, onCleanup, Show, useContext } from "solid-js";
import { relativeTo } from "../../model/externalEditor";
import { SentAttachments } from "../attach/Attach";
import { PathLink } from "../details/PathLink";
import { PathIndexContext } from "./pathIndex";
import { copyText } from "../../app/clipboard";
import { Chip } from "../../ui/Chip";
import { Icon } from "../../ui/Icon";
import { IconButton } from "../../ui/IconButton";
import { ariaBool } from "../../ui/aria";
import { RunningFor } from "./ActivityLine";
import { toolSummary, type Block, type ToolCall } from "./conversation";
import { LINK_LOOK } from "./FlowGraph";
import { Markdown } from "./Markdown";

/** Who said what, by name: an agent of the team, or "You". */
export type Names = {
  /** The name of the agent `agentId` of session `sessionId`; `null` is the user. */
  of(sessionId: string, agentId: string | null): string;
  /** The colour of an agent of the team. */
  color(sessionId: string, agentId: string | null): string;
};

/** How long the check mark stays after a copy. */
const COPIED_MS = 1500;

/** A copy icon: puts `text` on the clipboard and shows a check mark for a moment. */
function CopyButton(props: { text: string }) {
  const [copied, setCopied] = createSignal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(timer));
  const copy = async () => {
    if (!(await copyText(props.text))) return;
    setCopied(true);
    clearTimeout(timer);
    timer = setTimeout(() => setCopied(false), COPIED_MS);
  };
  return (
    <button
      type="button"
      aria-label={copied() ? "Copied" : "Copy message"}
      title={copied() ? "Copied" : "Copy message"}
      onClick={() => void copy()}
      // Shown on a phone (no hover there); on the desk when the card is hovered or focused.
      class="-my-2 -mr-2 flex min-h-11 min-w-11 items-center justify-center rounded-small text-muted hover:bg-selected hover:text-text focus-visible:opacity-100 desk:min-h-0 desk:min-w-0 desk:p-1 desk:opacity-0 desk:[.group:hover_&]:opacity-100"
    >
      <Icon name={copied() ? "copied" : "copy"} />
    </button>
  );
}

/** A message card: who in their colour, then what. */
export function Card(props: {
  who: JSX.Element;
  color?: string;
  /** The card's outline and a tint: a card that waits for the user. */
  tone?: string;
  /** The user's own message: a slightly different background from the agents'. */
  own?: boolean;
  /** The message as written; given, hovering the card shows a button that copies it. */
  copy?: string;
  children: JSX.Element;
}) {
  return (
    <div
      data-own={props.own === true ? "" : undefined}
      class={[
        "group flex flex-col gap-1 rounded-box border border-line px-4 py-3",
        // The user's own: the card colour with a touch of the accent, subtle but visible.
        props.own === true
          ? "bg-[color-mix(in_srgb,var(--c-accent)_12%,var(--c-card))]"
          : "bg-card",
      ]}
      style={
        props.tone === undefined
          ? undefined
          : {
              "border-color": props.tone,
              background: `color-mix(in srgb, ${props.tone} 8%, var(--c-card))`,
            }
      }
    >
      <div class="flex items-center justify-between gap-2">
        <div class="text-small font-medium" style={{ color: props.color ?? props.tone }}>
          {props.who}
        </div>
        <Show when={props.copy}>{(text) => <CopyButton text={text()} />}</Show>
      </div>
      {props.children}
    </div>
  );
}

/** A line under the cards, muted: what happened without a card of its own. */
function Fold(props: {
  label: string;
  /** After the label, on the line that stays when the fold is closed. */
  trailing?: JSX.Element;
  open: boolean;
  onToggle: () => void;
  children: JSX.Element;
}) {
  return (
    <div class="flex flex-col gap-1">
      <button
        type="button"
        aria-expanded={ariaBool(props.open)}
        onClick={() => props.onToggle()}
        class="flex min-h-11 items-center gap-1 self-start rounded-small px-1 text-left text-small text-muted hover:bg-selected hover:text-text desk:min-h-0"
      >
        <Icon name={props.open ? "unfolded" : "folded"} size={16} />
        {props.label}
        {props.trailing}
      </button>
      <Show when={props.open}>
        <div class="ml-2 flex flex-col gap-1 border-l border-line pl-3">{props.children}</div>
      </Show>
    </div>
  );
}

const STATUS_COLOR: Record<ToolCall["status"], string> = {
  running: "var(--c-state-working)",
  completed: "var(--c-state-done)",
  failed: "var(--c-state-error)",
  declined: "var(--c-muted)",
};

/** A call that runs: not finished, and its turn did not end. */
const isRunning = (call: ToolCall): boolean => call.status === "running" && !call.interrupted;

function Call(props: { call: ToolCall; ctx: BlocksContext }) {
  const index = useContext(PathIndexContext);
  // Kept with the runs' state, by the call's key: every event rebuilds the calls.
  const openKey = () => `call:${props.call.key}`;
  const open = () => props.ctx.isOpen(openKey());
  const status = () =>
    props.call.interrupted
      ? "interrupted"
      : props.call.status === "completed"
        ? ""
        : props.call.status;
  return (
    <div class="flex min-w-0 flex-col gap-1">
      <button
        type="button"
        aria-expanded={ariaBool(open())}
        onClick={() => props.ctx.toggle(openKey())}
        class="flex min-h-11 min-w-0 items-center gap-2 rounded-small px-1 text-left text-small hover:bg-selected desk:min-h-0"
      >
        <span
          class="inline-block size-2 flex-none rounded-full"
          style={{ background: STATUS_COLOR[props.call.status] }}
        />
        <span class="flex-none text-muted">{props.call.name}</span>
        <span class="min-w-0 truncate font-code text-mono">{props.call.title}</span>
        <Show
          when={isRunning(props.call)}
          fallback={
            <Show when={status() !== ""}>
              <span class="flex-none text-muted">{status()}</span>
            </Show>
          }
        >
          <RunningFor since={props.call.ts} class="flex-none text-muted" />
        </Show>
      </button>
      <Show when={props.call.locations.length > 0}>
        <span class="flex flex-wrap gap-x-3 gap-y-1 pl-5 font-code text-small text-muted">
          <For each={props.call.locations}>
            {(path) => (
              <PathLink target={{ path }}>{relativeTo(path, index?.().roots ?? [])}</PathLink>
            )}
          </For>
        </span>
      </Show>
      <Show when={open()}>
        <pre class="m-0 max-h-80 overflow-auto rounded-box border border-line bg-panel px-3 py-2 font-code text-mono whitespace-pre-wrap text-code-default">
          {props.call.output ?? (props.call.status === "running" ? "Running…" : "No output.")}
        </pre>
        <For each={props.call.permissions}>
          {(asked) => (
            <span class="pl-1 text-small text-muted">
              {asked.outcome.state === "resolved"
                ? `Permission: ${DECISION_WORDS[asked.outcome.decision]}`
                : asked.outcome.state === "lapsed"
                  ? "Permission: nobody answered in time"
                  : asked.outcome.state === "deciding"
                    ? "Permission: being decided"
                    : "Permission: waits for you"}
            </span>
          )}
        </For>
      </Show>
    </div>
  );
}

export const DECISION_WORDS = {
  allow: "allowed once",
  allow_session: "allowed for this agent",
  deny: "denied",
} as const;

/** When a message that waits reaches the agent, after "Queued: delivered when". */
const QUEUED_WORDS: Record<InputWait, string> = {
  preparing: "the repos are ready",
  shipping: "the ship is done",
  slot: "a slot frees up",
  turn_end: "the agent's turn ends",
  next_step: "the agent finishes its current step",
  workflow: "the workflow gives the agent its turn",
};

const KIND_WORDS: Record<AgentMessage["kind"], string> = {
  dispatch: "Prompt",
  note: "Note",
  report: "Report",
  question: "Question",
};

function MessageCard(props: { block: Extract<Block, { kind: "message" }>; names: Names }) {
  const m = () => props.block.message;
  const other = () =>
    props.block.direction === "sent"
      ? props.names.of(m().to_session_id, m().to_agent_id)
      : props.names.of(m().from_session_id, m().from_agent_id);
  const color = () => LINK_LOOK[props.block.link].color;
  return (
    <Card
      copy={m().body}
      who={
        <span class="flex flex-wrap items-center gap-2">
          <Chip color={color()}>{KIND_WORDS[m().kind]}</Chip>
          <span style={{ color: color() }}>
            {props.block.direction === "sent" ? "to" : "from"} {other()}
          </span>
        </span>
      }
    >
      <Markdown text={m().body} />
    </Card>
  );
}

/** What every view of a block gets: the block, and how to read who said what. */
type ViewProps<K extends Block["kind"]> = {
  block: Extract<Block, { kind: K }>;
  ctx: BlocksContext;
};

type BlocksContext = {
  agentName: string;
  agentColor: string;
  names: Names;
  /** The session whose messages these are: where their attachments are served from. */
  sessionId: string;
  deletedAttachments: readonly string[];
  asks: (block: Extract<Block, { kind: "question" | "permission" }>) => JSX.Element;
  /** Takes a queued message of the user's back into the message box; absent where there is none. */
  editQueued?: (block: Extract<Block, { kind: "user" }>) => void;
  isOpen: (key: string) => boolean;
  toggle: (key: string) => void;
  close: (keys: readonly string[]) => void;
};

/**
 * A run's key is its first call's, and runs split and join as a permission is asked and
 * answered. So a run is open when the run of any of its calls was opened: joined to another, it
 * stays open.
 */
const runKeys = (calls: readonly ToolCall[]): string[] => calls.map((call) => `tools:${call.key}`);
const runOpen = (ctx: BlocksContext, calls: readonly ToolCall[]): boolean =>
  runKeys(calls).some((key) => ctx.isOpen(key));

const VIEWS: { [K in Block["kind"]]: (props: ViewProps<K>) => JSX.Element } = {
  user: (props) => (
    <Card who="You" color="var(--c-accent)" own copy={props.block.text}>
      <span class="break-words whitespace-pre-wrap">{props.block.text}</span>
      <SentAttachments
        sessionId={props.ctx.sessionId}
        files={props.block.attachments}
        deleted={props.ctx.deletedAttachments}
      />
      <Show when={props.block.queued}>
        {(until) => (
          <span class="flex items-center gap-2">
            <span data-part="queued" class="min-w-0 flex-1 text-small text-muted">
              Queued: delivered when {QUEUED_WORDS[until()]}
            </span>
            {/* Calin still holds it: the user can take it back (Arrow up does it on a desk). */}
            <Show when={props.block.editable ? props.ctx.editQueued : undefined}>
              {(edit) => (
                <IconButton
                  icon="editQueued"
                  label="Edit this queued message"
                  tooltipPlacement="above"
                  onClick={() => edit()(props.block)}
                />
              )}
            </Show>
          </span>
        )}
      </Show>
    </Card>
  ),
  text: (props) => (
    <Card who={props.ctx.agentName} color={props.ctx.agentColor} copy={props.block.text}>
      <Markdown text={props.block.text} streaming={props.block.streaming} />
      <Show when={props.block.streaming}>
        <span class="text-small text-muted">Writing…</span>
      </Show>
    </Card>
  ),
  tools: (props) => (
    <Fold
      label={toolSummary(props.block.calls)}
      trailing={
        <Show when={props.block.calls.find(isRunning)}>
          {(call) => (
            <>
              {" · "}
              <RunningFor since={call().ts} />
            </>
          )}
        </Show>
      }
      open={runOpen(props.ctx, props.block.calls)}
      onToggle={() =>
        runOpen(props.ctx, props.block.calls)
          ? props.ctx.close(runKeys(props.block.calls))
          : props.ctx.toggle(runKeys(props.block.calls)[0])
      }
    >
      {/* Keyed: a call that changes updates its row, the other rows stay as they are. */}
      <For each={props.block.calls} keyed={(call) => call.key}>
        {(call) => <Call call={call()} ctx={props.ctx} />}
      </For>
    </Fold>
  ),
  message: (props) => <MessageCard block={props.block} names={props.ctx.names} />,
  // In an expression: an answer that arrives later replaces the card.
  question: (props) => <>{props.ctx.asks(props.block)}</>,
  permission: (props) => <>{props.ctx.asks(props.block)}</>,
  error: (props) => (
    <Card who="Error" tone="var(--c-state-error)">
      <span class="break-words whitespace-pre-wrap">{props.block.message}</span>
    </Card>
  ),
  subagent: (props) => (
    <Fold
      label={`Subagent ${props.block.name} · ${counted(props.block.calls, "tool call", "tool calls")}`}
      open={props.ctx.isOpen(props.block.key)}
      onToggle={() => props.ctx.toggle(props.block.key)}
    >
      <BlockList
        blocks={props.block.blocks}
        ctx={{ ...props.ctx, agentName: props.block.name, agentColor: "var(--c-muted)" }}
      />
    </Fold>
  ),
  event: (props) => (
    <span class="px-1 text-small text-muted">
      {props.block.text}
      <Show when={props.block.href}>
        {(to) => (
          <>
            {" "}
            <a href={to()} class="text-accent">
              Review in Settings
            </a>
          </>
        )}
      </Show>
    </span>
  ),
};

/** The line across a conversation where the user's last visit ended: what follows is new. */
function NewMark() {
  return (
    <div
      role="separator"
      aria-label="New since your last visit"
      data-part="new-mark"
      class="flex items-center gap-3 py-1 text-small text-muted"
    >
      <span class="wavy-line flex-1" />
      New
      <span class="wavy-line flex-1" />
    </div>
  );
}

function BlockList(props: { blocks: readonly Block[]; ctx: BlocksContext; newFrom?: string }) {
  // Keyed by the block's own key: a streamed text updates its card, the others stay.
  return (
    <For each={props.blocks} keyed={(block) => block.key}>
      {(block) => (
        <>
          <Show when={block().key === props.newFrom}>
            <NewMark />
          </Show>
          <Dynamic
            component={VIEWS[block().kind] as (props: ViewProps<Block["kind"]>) => JSX.Element}
            block={block()}
            ctx={props.ctx}
          />
        </>
      )}
    </For>
  );
}

/** The blocks of a conversation; `asks` renders what waits for the user (questions, permissions). */
export function Blocks(props: {
  blocks: readonly Block[];
  /** Who the agent is: its name and colour on its own messages. */
  agentName: string;
  agentColor: string;
  names: Names;
  /** The session the blocks are of, and the attachments of it that were deleted since. */
  sessionId: string;
  deletedAttachments?: readonly string[];
  asks: (block: Extract<Block, { kind: "question" | "permission" }>) => JSX.Element;
  /** Key of the first block that came after the user's last visit: the New mark goes before it. */
  newFrom?: string;
  /** Takes a queued message of the user's back into the message box. */
  onEditQueued?: (block: Extract<Block, { kind: "user" }>) => void;
}) {
  const [opened, setOpened] = createSignal<ReadonlySet<string>>(new Set());
  const ctx: BlocksContext = {
    get editQueued() {
      return props.onEditQueued;
    },
    get agentName() {
      return props.agentName;
    },
    get agentColor() {
      return props.agentColor;
    },
    get names() {
      return props.names;
    },
    get sessionId() {
      return props.sessionId;
    },
    get deletedAttachments() {
      return props.deletedAttachments ?? [];
    },
    asks: (block) => props.asks(block),
    isOpen: (key) => opened().has(key),
    toggle: (key) =>
      setOpened((was) => {
        const next = new Set(was);
        if (!next.delete(key)) next.add(key);
        return next;
      }),
    close: (keys) =>
      setOpened((was) => {
        const next = new Set(was);
        for (const key of keys) next.delete(key);
        return next;
      }),
  };
  return <BlockList blocks={props.blocks} ctx={ctx} newFrom={props.newFrom} />;
}
