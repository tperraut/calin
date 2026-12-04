// The blocks of a conversation as a person reads them: messages in cards, each run of tool
// calls folded to one line that opens to the calls, each call to its result.
import type { AgentMessage } from "@calin/client/gen/AgentMessage";
import { counted } from "@calin/client/words";
import type { JSX } from "@solidjs/web";
import { createSignal, For, Match, Show, Switch } from "solid-js";
import { Chip } from "../../ui/Chip";
import { Icon } from "../../ui/Icon";
import { ariaBool } from "../../ui/aria";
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

/** A message card: who in their colour, then what. */
export function Card(props: {
  who: JSX.Element;
  color?: string;
  /** The card's outline and a tint: a card that waits for the user. */
  tone?: string;
  children: JSX.Element;
}) {
  return (
    <div
      class="flex flex-col gap-1 rounded-box border border-line bg-card px-4 py-3"
      style={
        props.tone === undefined
          ? undefined
          : {
              "border-color": props.tone,
              background: `color-mix(in srgb, ${props.tone} 8%, var(--c-card))`,
            }
      }
    >
      <div class="text-small font-medium" style={{ color: props.color ?? props.tone }}>
        {props.who}
      </div>
      {props.children}
    </div>
  );
}

/** A line under the cards, muted: what happened without a card of its own. */
function Fold(props: {
  label: string;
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

function Call(props: { call: ToolCall }) {
  const [open, setOpen] = createSignal(false);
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
        onClick={() => setOpen((was) => !was)}
        class="flex min-h-11 min-w-0 items-center gap-2 rounded-small px-1 text-left text-small hover:bg-selected desk:min-h-0"
      >
        <span
          class="inline-block size-2 flex-none rounded-full"
          style={{ background: STATUS_COLOR[props.call.status] }}
        />
        <span class="flex-none text-muted">{props.call.name}</span>
        <span class="min-w-0 truncate font-code text-mono">{props.call.title}</span>
        <Show when={status() !== ""}>
          <span class="flex-none text-muted">{status()}</span>
        </Show>
      </button>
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
  allow_session: "allowed for this session",
  deny: "denied",
} as const;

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

/** The blocks of a conversation; `children` renders what waits for the user (questions, permissions). */
export function Blocks(props: {
  blocks: readonly Block[];
  /** Who the agent is: its name and colour on its own messages. */
  agentName: string;
  agentColor: string;
  names: Names;
  asks: (block: Extract<Block, { kind: "question" | "permission" }>) => JSX.Element;
}) {
  const [opened, setOpened] = createSignal<ReadonlySet<string>>(new Set());
  const isOpen = (key: string) => opened().has(key);
  const toggle = (key: string) =>
    setOpened((was) => {
      const next = new Set(was);
      if (!next.delete(key)) next.add(key);
      return next;
    });
  return (
    <For each={props.blocks}>
      {(block) => (
        <Switch>
          <Match when={block.kind === "user" && block}>
            {(user) => (
              <Card who="You" color="var(--c-accent)">
                <span class="break-words whitespace-pre-wrap">{user().text}</span>
                <Show when={user().attachments.length > 0}>
                  <span class="text-small text-muted">
                    {counted(user().attachments.length, "file attached", "files attached")}
                  </span>
                </Show>
              </Card>
            )}
          </Match>
          <Match when={block.kind === "text" && block}>
            {(text) => (
              <Card who={props.agentName} color={props.agentColor}>
                <Markdown text={text().text} streaming={text().streaming} />
                <Show when={text().streaming}>
                  <span class="text-small text-muted">Writing…</span>
                </Show>
              </Card>
            )}
          </Match>
          <Match when={block.kind === "tools" && block}>
            {(tools) => (
              <Fold
                label={toolSummary(tools().calls)}
                open={isOpen(tools().key)}
                onToggle={() => toggle(tools().key)}
              >
                <For each={tools().calls}>{(call) => <Call call={call} />}</For>
              </Fold>
            )}
          </Match>
          <Match when={block.kind === "message" && block}>
            {(message) => <MessageCard block={message()} names={props.names} />}
          </Match>
          <Match when={(block.kind === "question" || block.kind === "permission") && block}>
            {(ask) => props.asks(ask() as Extract<Block, { kind: "question" | "permission" }>)}
          </Match>
          <Match when={block.kind === "error" && block}>
            {(error) => (
              <Card who="Error" tone="var(--c-state-error)">
                <span class="break-words whitespace-pre-wrap">{error().message}</span>
              </Card>
            )}
          </Match>
          <Match when={block.kind === "subagent" && block}>
            {(sub) => (
              <Fold
                label={`Subagent ${sub().name} · ${counted(sub().calls, "tool call", "tool calls")}`}
                open={isOpen(sub().key)}
                onToggle={() => toggle(sub().key)}
              >
                <Blocks
                  blocks={sub().blocks}
                  agentName={sub().name}
                  agentColor="var(--c-muted)"
                  names={props.names}
                  asks={props.asks}
                />
              </Fold>
            )}
          </Match>
          <Match when={block.kind === "event" && block}>
            {(event) => <span class="px-1 text-small text-muted">{event().text}</span>}
          </Match>
        </Switch>
      )}
    </For>
  );
}
