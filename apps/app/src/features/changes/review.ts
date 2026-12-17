import { readStored, writeStored } from "@calin/client/storage";
import type { Session } from "@calin/client/gen/Session";
import type { SessionStatus } from "@calin/client/gen/SessionStatus";
import { createSignal } from "solid-js";
import type { LineAnchor } from "./lineDiff";

/**
 * A comment the user wrote on one line of the task's changes. The server has no comment model:
 * comments live in this browser until they are sent, all at once, as one message.
 */
export type LineComment = LineAnchor & {
  id: string;
  /** The repo's name and the file's path in it. */
  repo: string;
  path: string;
  branch?: string;
  base?: string;
  /** The line as it read when the comment was written, quoted in the message. */
  code: string;
  text: string;
  /** The agent it was sent to; absent while not sent yet. */
  sentTo?: string;
};

/** Where an agent of the task takes a message: the session whose lead it is. */
export type ReviewTarget = { session: string; name: string; ready: boolean };

export type ReviewState = { comments: LineComment[]; target?: string };

export const reviewKey = (task: string): string => `calin.app.review.v1.${task}`;

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value);

function readComment(value: unknown): LineComment | undefined {
  if (!isRecord(value)) return undefined;
  const { id, repo, path, code, text, side, line, sentTo, branch, base } = value;
  if (
    typeof id !== "string" ||
    typeof repo !== "string" ||
    typeof path !== "string" ||
    typeof code !== "string" ||
    typeof text !== "string" ||
    (side !== "old" && side !== "new") ||
    typeof line !== "number"
  )
    return undefined;
  return {
    id,
    repo,
    path,
    branch: typeof branch === "string" ? branch : undefined,
    base: typeof base === "string" ? base : undefined,
    code,
    text,
    side,
    line,
    sentTo: typeof sentTo === "string" ? sentTo : undefined,
  };
}

/** What this browser kept for a task, checked field by field: it may come from another build. */
export function loadReview(task: string): ReviewState {
  const stored = readStored(reviewKey(task));
  if (!isRecord(stored)) return { comments: [] };
  const comments = Array.isArray(stored.comments)
    ? stored.comments.flatMap((value) => readComment(value) ?? [])
    : [];
  return { comments, target: typeof stored.target === "string" ? stored.target : undefined };
}

type CommentLine = Omit<LineComment, "id" | "text" | "sentTo">;

export const sameLine = (comment: LineComment, where: CommentLine): boolean =>
  comment.repo === where.repo &&
  comment.path === where.path &&
  comment.side === where.side &&
  comment.line === where.line &&
  (comment.side === "new" ||
    (comment.code === where.code &&
      comment.branch === where.branch &&
      (comment.base === undefined || comment.base === where.base)));

/** States in which a session takes a message (api.rs, Semantics: Messages). */
const TAKES_MESSAGES: readonly SessionStatus[] = [
  "running",
  "review",
  "waiting",
  "failed",
  "cancelled",
];

/**
 * The agents a review can go to: the task's planner (its root session's lead), then the lead of
 * each session it dispatched. The message route reaches a session's lead, so these are the
 * agents a message can reach.
 */
export function reviewTargets(task: string, sessions: readonly Session[]): ReviewTarget[] {
  const root = sessions.find((session) => session.id === task);
  if (root === undefined) return [];
  const ready = (session: Session) => TAKES_MESSAGES.includes(session.status);
  const children = sessions
    .filter((session) => session.id !== root.id && session.root_session_id === root.id)
    .sort((a, b) => a.created_at - b.created_at);
  return [
    { session: root.id, name: "planner", ready: ready(root) },
    ...children.map((child) => ({ session: child.id, name: child.title, ready: ready(child) })),
  ];
}

/**
 * Text from the agent's worktree (a file name, a line) as one inert line: a control character
 * other than a tab is written as an escape, so a crafted file name cannot add lines that read as
 * the user's own words.
 */
export function inert(text: string): string {
  let out = "";
  for (const char of text) {
    const code = char.charCodeAt(0);
    const control = (code < 0x20 && char !== "\t") || code === 0x7f;
    out += control ? `\\u${code.toString(16).padStart(4, "0")}` : char;
  }
  return out;
}

function lineLabel(comment: LineComment): string {
  const line = `line ${comment.line}`;
  if (comment.side === "new") return line;
  const target = comment.branch ? ` against ${inert(comment.branch)}` : "";
  return `${line} (removed${target})`;
}

/** The one message that carries every comment: each file, line, the line itself and the comment. */
export function reviewMessage(comments: readonly LineComment[]): string {
  const count = comments.length === 1 ? "1 comment" : `${comments.length} comments`;
  const parts = comments.map((comment, at) => {
    const code = comment.code.trim() === "" ? "(an empty line)" : inert(comment.code);
    const text = comment.text
      .split("\n")
      .map((line) => `   ${line}`)
      .join("\n");
    return `${at + 1}. ${inert(`${comment.repo}/${comment.path}`)}, ${lineLabel(comment)}:\n   > ${code}\n${text}`;
  });
  return [`Review of the changes: ${count}. Please address each one.`, "", parts.join("\n\n")].join(
    "\n",
  );
}

let lastId = 0;
const newId = (): string => `${Date.now().toString(36)}-${(lastId += 1)}`;

export type Review = ReturnType<typeof createReview>;

/** The comments of one task and the agent chosen to receive them, kept in this browser. */
export function createReview(task: string) {
  // What writers decide from: a plain copy, so a write never reads the signal (as ui.ts does).
  let current = loadReview(task);
  const [state, setState] = createSignal<ReviewState>(current);
  const change = (next: (from: ReviewState) => ReviewState) => {
    current = next(current);
    writeStored(reviewKey(task), current);
    setState(current);
  };
  return {
    comments: (): readonly LineComment[] => state().comments,
    unsent: (): readonly LineComment[] => state().comments.filter((c) => c.sentTo === undefined),
    target: (): string | undefined => state().target,
    setTarget(session: string): void {
      change((from) => ({ ...from, target: session }));
    },
    /** Writes the comment of a line: a new one, or the text of the unsent one already there. */
    write(where: CommentLine, text: string): void {
      change((from) => {
        const at = from.comments.findIndex((c) => c.sentTo === undefined && sameLine(c, where));
        const comments = [...from.comments];
        if (at >= 0) comments[at] = { ...comments[at], ...where, text };
        else comments.push({ ...where, id: newId(), text });
        return { ...from, comments };
      });
    },
    remove(id: string): void {
      change((from) => ({ ...from, comments: from.comments.filter((c) => c.id !== id) }));
    },
    markSent(ids: readonly string[], to: string): void {
      change((from) => ({
        ...from,
        comments: from.comments.map((c) => (ids.includes(c.id) ? { ...c, sentTo: to } : c)),
      }));
    },
  };
}
