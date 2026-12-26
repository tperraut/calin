// One agent's conversation as the Flow view reads it: the session's transcript (the shared
// event fold, @calin/client/sessionView) cut down to that agent and turned into blocks a
// person reads, with runs of tool calls folded to one line. Pure.
import type { AgentMessage } from "@calin/client/gen/AgentMessage";
import type { Attachment } from "@calin/client/gen/Attachment";
import type { InputWait } from "@calin/client/gen/InputWait";
import type { ItemStatus } from "@calin/client/gen/ItemStatus";
import type { PermissionRequest } from "@calin/client/gen/PermissionRequest";
import type { Question } from "@calin/client/gen/Question";
import type { ToolKind } from "@calin/client/gen/ToolKind";
import type {
  PermissionOutcome,
  QuestionOutcome,
  SessionView,
  ToolPermission,
  TranscriptEntry,
} from "@calin/client/sessionView";
import { sizeWords } from "@calin/client/sizes";
import { entryAgent, transcriptRows } from "@calin/client/transcriptRows";
import { counted, formatDuration } from "@calin/client/words";
import { href } from "../../app/address";
import type { LinkKind } from "./team";

export type ToolCall = {
  key: string;
  name: string;
  kind: ToolKind;
  /** One line: the command, the file. */
  title: string;
  status: ItemStatus;
  /** The turn ended while it ran: it will not finish. */
  interrupted: boolean;
  output: string | null;
  /** Absolute paths of the files it reads or writes, when known. */
  locations: readonly string[];
  ts: number;
  /** Decisions taken on it, oldest first. */
  permissions: readonly ToolPermission[];
};

export type Block =
  | {
      kind: "user";
      key: string;
      /** The message's event id: what taking it back names. */
      id: string;
      text: string;
      attachments: readonly Attachment[];
      /** What it waits for before the agent has it; absent once delivered. */
      queued?: InputWait;
      /** Queued and still held by Calin: the user can take it back to edit it. */
      editable: boolean;
    }
  | { kind: "text"; key: string; text: string; streaming: boolean }
  | { kind: "tools"; key: string; calls: readonly ToolCall[] }
  | {
      kind: "message";
      key: string;
      direction: "sent" | "received";
      /** How the Flow view draws it: prompt, report or question. */
      link: LinkKind;
      message: AgentMessage;
    }
  | { kind: "question"; key: string; question: Question; outcome: QuestionOutcome }
  | {
      kind: "permission";
      key: string;
      request: PermissionRequest;
      outcome: PermissionOutcome;
    }
  | { kind: "error"; key: string; message: string }
  | { kind: "subagent"; key: string; name: string; blocks: readonly Block[]; calls: number }
  | { kind: "event"; key: string; text: string; href?: string };

/** What the agent is to its session: its lead (reached by the message route), or one of its subagents. */
export type AgentPlace = { agentId: string; lead: boolean };

const callOf = (entry: Extract<TranscriptEntry, { kind: "item" }>): ToolCall | undefined => {
  const content = entry.item.content;
  if (content.kind !== "tool") return undefined;
  return {
    key: entry.key,
    name: content.name,
    kind: content.tool_kind,
    title: content.title,
    status: entry.item.status,
    interrupted: entry.interrupted,
    output: content.output,
    locations: content.locations,
    ts: entry.ts,
    permissions: entry.permissions ?? [],
  };
};

const pending = (asked: { outcome: PermissionOutcome }) => asked.outcome.state === "pending";

/**
 * How a message draws, as the graph's links do: a note going up (to the user, or to the
 * session that dispatched the sender's) reports; any other note asks, like a prompt.
 */
export function messageLink(message: AgentMessage, parentSession: string | undefined): LinkKind {
  if (message.kind === "dispatch") return "prompt";
  if (message.kind !== "note") return message.kind;
  const up = message.to_agent_id === null || message.to_session_id === parentSession;
  return up ? "report" : "prompt";
}

/** The session that dispatched this one: the sender of the first brief it received. */
export function parentOf(entries: readonly TranscriptEntry[]): string | undefined {
  for (const entry of entries)
    if (
      entry.kind === "message" &&
      entry.direction === "received" &&
      entry.message.kind === "dispatch"
    )
      return entry.message.from_session_id;
  return undefined;
}

/** The blocks of `entries`, in order, with each run of tool calls in one block. */
export function blocksOf(
  entries: readonly TranscriptEntry[],
  parentSession: string | undefined = parentOf(entries),
): Block[] {
  const blocks: Block[] = [];
  let run: ToolCall[] = [];
  const flush = () => {
    if (run.length > 0) blocks.push({ kind: "tools", key: `tools:${run[0].key}`, calls: run });
    run = [];
  };
  const push = (block: Block) => {
    flush();
    blocks.push(block);
  };
  for (const entry of entries) {
    switch (entry.kind) {
      case "user":
        push({
          kind: "user",
          key: entry.key,
          id: entry.id,
          text: entry.text,
          attachments: entry.attachments,
          queued: entry.queued,
          editable: entry.queued !== undefined && entry.written !== true,
        });
        break;
      case "item": {
        const call = callOf(entry);
        if (call !== undefined) {
          run.push(call);
          // A call that waits for the user ends its run: the question stands on its own.
          for (const asked of call.permissions.filter(pending))
            push({
              kind: "permission",
              key: `permission:${asked.request.id}`,
              request: asked.request,
              outcome: asked.outcome,
            });
        } else if (entry.item.content.kind === "text" && entry.item.content.text.trim() !== "") {
          push({
            kind: "text",
            key: entry.key,
            text: entry.item.content.text,
            streaming: entry.item.status === "running" && !entry.interrupted,
          });
        }
        break;
      }
      case "message":
        push({
          kind: "message",
          key: entry.key,
          direction: entry.direction,
          link: messageLink(entry.message, parentSession),
          message: entry.message,
        });
        break;
      case "question":
        push({
          kind: "question",
          key: entry.key,
          question: entry.question,
          outcome: entry.outcome,
        });
        break;
      case "permission":
        // Calin is answering it: the row shows once the answer is in, not for the instant before.
        if (entry.outcome.state === "deciding") break;
        push({
          kind: "permission",
          key: entry.key,
          request: entry.request,
          outcome: entry.outcome,
        });
        break;
      case "error":
        push({ kind: "error", key: entry.key, message: entry.message });
        break;
      case "pull_request":
        push({
          kind: "event",
          key: entry.key,
          text: `Pull request #${entry.pullRequest.number} ${entry.what}: ${entry.pullRequest.title}`,
        });
        break;
      case "repo":
        push({ kind: "event", key: entry.key, text: `Repo attached: ${entry.repo.name}` });
        break;
      case "freed":
        push({
          kind: "event",
          key: entry.key,
          text: freedText(entry),
        });
        break;
      case "proposed":
        push({
          kind: "event",
          key: entry.key,
          text: `Proposed ${wordList(entry.keys)} ${entry.keys.length === 1 ? "command" : "commands"} for ${entry.repoName}: ${entry.reason}. Nothing changes until you accept them`,
          href: href({ view: "settings", page: "projects" }),
        });
        break;
      case "workflow":
        break;
    }
  }
  flush();
  return blocks;
}

/**
 * The conversation of one agent of a session: a lead sees its own entries, the user's and the
 * session's, with each of its subagents folded to one block; a subagent sees its own only.
 */
export function conversationOf(view: SessionView, place: AgentPlace, recentOnly = false): Block[] {
  const parent = parentOf(view.transcript);
  if (!place.lead) {
    return blocksOf(
      view.transcript.filter((entry) => entryAgent(entry) === place.agentId),
      parent,
    );
  }
  const keys = recentOnly ? view.contextKeys : undefined;
  const entries = keys ? view.transcript.filter((row) => !keys.has(row.key)) : view.transcript;
  const rows = transcriptRows(entries, view.agents, view.subagentCalls, null);
  const blocks: Block[] = [];
  let mine: TranscriptEntry[] = [];
  const flush = () => {
    blocks.push(...blocksOf(mine, parent));
    mine = [];
  };
  for (const row of rows) {
    if (row.kind === "subagent") {
      if (row.agent.parent_agent_id !== null && row.agent.parent_agent_id !== place.agentId)
        continue;
      flush();
      blocks.push({
        kind: "subagent",
        key: row.key,
        name: row.agent.role,
        blocks: blocksOf(row.entries, parent),
        calls: row.toolCalls,
      });
    } else {
      const owner = entryAgent(row.entry);
      // Entries of an earlier lead of the same session stay: they are this conversation too.
      const other = view.agents.find((agent) => agent.id === owner);
      if (owner === null || owner === place.agentId || other?.kind === "process")
        mine.push(row.entry);
    }
  }
  flush();
  return blocks;
}

const TOOL_WORDS: Partial<Record<ToolKind, [string, string, string]>> = {
  read: ["read", "file", "files"],
  edit: ["edited", "file", "files"],
  delete: ["deleted", "file", "files"],
  move: ["moved", "file", "files"],
  search: ["searched", "time", "times"],
  execute: ["ran", "command", "commands"],
  fetch: ["fetched", "page", "pages"],
  task: ["started", "task", "tasks"],
};

/** A tool as a person names it: an MCP server's tool without its prefix (`calin send_message`). */
export const toolName = (name: string): string => name.replace(/^mcp__([^_]+)__/, "$1 ");

/** "Read 3 files, edited 1 file, ran 2 commands · 4 min": a run of tool calls in one line. */
export function toolSummary(calls: readonly ToolCall[]): string {
  const byKind = new Map<string, number>();
  const others = new Set<string>();
  for (const call of calls) {
    if (TOOL_WORDS[call.kind] === undefined) others.add(toolName(call.name));
    else byKind.set(call.kind, (byKind.get(call.kind) ?? 0) + 1);
  }
  const parts = [...byKind].map(([kind, count]) => {
    const [verb, one, many] = TOOL_WORDS[kind as ToolKind]!;
    return `${verb} ${counted(count, one, many)}`;
  });
  if (others.size > 0) parts.push(`used ${[...others].join(", ")}`);
  const text = parts.join(", ");
  const sentence = text.charAt(0).toUpperCase() + text.slice(1);
  const spent = calls.length > 1 ? calls[calls.length - 1].ts - calls[0].ts : 0;
  return spent >= 1000 ? `${sentence} · ${formatDuration(spent)}` : sentence;
}

/** The agent's open asks of the user, newest last: what the needs-you cards answer. */
export const waitsOn = (blocks: readonly Block[]): Block[] =>
  blocks.filter(
    (block) =>
      (block.kind === "question" && block.outcome.state === "pending") ||
      (block.kind === "permission" && block.outcome.state === "pending"),
  );

/** What freeing one worktree did, in one line: the folders, then how the repo's clean command ended. */
function freedText(entry: Extract<TranscriptEntry, { kind: "freed" }>): string {
  const head =
    entry.folders.length > 0
      ? `Build folders freed in ${entry.repoName}: ${entry.folders.join(", ")} (${sizeWords(entry.bytes)})`
      : `No build folder left to free in ${entry.repoName}`;
  const clean = entry.clean;
  if (clean === null) return head;
  const ended =
    clean.end === "succeeded"
      ? "clean ran"
      : clean.end === "timed_out"
        ? "clean timed out and was stopped"
        : `clean failed${clean.detail ? ` (${clean.detail})` : ""}`;
  const changed =
    clean.changed_tracked.length > 0
      ? `; clean changed tracked files: ${clean.changed_tracked.join(", ")}`
      : "";
  return `${head}; ${ended}${changed}`;
}

/** `a`, `a and b`, `a, b and c`. */
function wordList(words: readonly string[]): string {
  if (words.length <= 1) return words.join("");
  return `${words.slice(0, -1).join(", ")} and ${words.at(-1)}`;
}
