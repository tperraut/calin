import { createEffect, createMemo, createSignal, onSettled, Show, useContext } from "solid-js";
import { createAction } from "../../app/action";
import { createFollowUp } from "./FollowUp";
import { AppDataContext } from "../../app/data";
import { createDraft } from "../../app/drafts";
import { messageOf } from "../../app/errors";
import { SEND_KEYS } from "../../app/keys";
import { canInterrupt } from "../../model/task";
import { ActiveDuration } from "../../ui/ActiveDuration";
import { IconButton } from "../../ui/IconButton";
import { StateIcon, StateLabel } from "../../ui/StateIcon";
import { Tooltip } from "../../ui/Tooltip";
import { ComposerBox } from "../attach/ComposerBox";
import { createStaging } from "../attach/staging";
import { Blocks, Card, type Names } from "./Blocks";
import { BoxShownContext } from "./boxShown";
import { Composer } from "./Composer";
import { ContextBadge } from "./ContextUsage";
import { PathIndexContext, pathIndexOf } from "./pathIndex";
import { conversationOf, type Block } from "./conversation";
import { createConversationWindow, readingPlace } from "./conversationWindow";
import { NotPaired, PermissionCard, QuestionCard, ResumeCard, stopOf } from "./NeedsYou";
import { agentColor, runsOn, type FlowAgent } from "./team";
import type { TeamData } from "./useTeam";
import { AgentSettings } from "./AgentSettings";
import { TaskStop } from "./TaskHeader";
import { useSessionView } from "./useSessionView";
import { joinedDraft, takeBack } from "./takeBack";

/** A block that asks the user something. */
type Asked = Extract<Block, { kind: "question" | "permission" }>;
/** A message of the user's. */
type UserBlock = Extract<Block, { kind: "user" }>;

/** The element that scrolls `element` into view: the conversation's list on a desk, the page on a phone. */
function scrollerOf(element: HTMLElement): HTMLElement {
  for (let at = element.parentElement; at !== null; at = at.parentElement) {
    const overflow = getComputedStyle(at).overflowY;
    if (overflow === "auto" || overflow === "scroll") return at;
  }
  return (document.scrollingElement as HTMLElement | null) ?? document.body;
}

/** Within this many pixels of the end, the user reads the newest and the list follows. */
const AT_END = 32;
const LOAD_OLDER_AT = 160;
const atEnd = (scroller: HTMLElement) =>
  scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight <= AT_END;
/** A pill over the end of the list: "Jump to new", "Bottom". */
const PILL = "flex items-center rounded-box border border-line bg-raised shadow-raised";
/** What a conversation shows while its past is still being replayed: one list, never a new one. */
const NO_BLOCKS: Block[] = [];

/** What the composer says about who a message reaches. */
export type Reach = { ok: true } | { ok: false; why: string };

/**
 * Whether the message route reaches an agent: it goes to a session's lead, so the current lead
 * of each session is reachable, and a subagent or a lead that was replaced is not.
 */
export function reachOf(agent: FlowAgent | undefined, agentId: string, leadName?: string): Reach {
  if (agent?.agentId === agentId) return { ok: true };
  const to = leadName === undefined ? "the agent that leads this team" : leadName;
  return {
    ok: false,
    why: `This agent cannot be written to: a message reaches only the agent that leads a team. Write to ${to} instead.`,
  };
}

/**
 * One agent's conversation (`?agent=`): what it was asked, what it said and did, its messages
 * with the other agents, and what waits for the user; then a box to write to it.
 */
export function AgentConversation(props: {
  task: string;
  paired: boolean;
  archived: boolean;
  agentId: string;
  team: TeamData;
  /** Another agent's conversation. */
  agentHref: (agentId: string) => string;
}) {
  const { api, sessions, ui } = useContext(AppDataContext);
  const followUp = createFollowUp(api, () => props.agentId);
  const node = createMemo(() =>
    props.team.graph()?.nodes.find((one) => one.agent?.id === props.agentId),
  );
  const sessionId = createMemo(() => node()?.session_id ?? undefined);
  const settings = createMemo(() => {
    const id = sessionId();
    return id === undefined ? undefined : { id, model: createAction(), effort: createAction() };
  });
  const member = createMemo(() =>
    props.team.model().agents.find((agent) => agent.sessionId === sessionId()),
  );
  const session = useSessionView(sessionId);
  const pathIndex = createMemo(() => pathIndexOf(session.view()));
  const subagent = () => node()?.agent?.kind === "subagent";
  // What this agent runs behind its turn (subagents, shell commands): the lead's own only.
  const background = () =>
    subagent() ? [] : (member()?.runningSubagents ?? []).map((one) => one.name);
  const name = () =>
    subagent()
      ? `${node()?.agent?.role ?? "subagent"} of ${member()?.name ?? "?"}`
      : (member()?.name ?? "Agent");
  const color = () =>
    member() === undefined || subagent() ? "var(--c-muted)" : agentColor(member()!);
  const activeTime = () => (subagent() ? undefined : member()?.activeTime);
  // A subagent of a Claude agent has no report of its own: the lead's covers the process.
  const context = () => (subagent() ? undefined : session.view().contextByAgent[props.agentId]);
  // Nothing until the replay is complete: the past then shows at once, at its end, instead of
  // one message after the other. The view is not read before, so the replay costs no drawing.
  const allBlocks = createMemo(() =>
    session.caughtUp()
      ? conversationOf(session.view(), { agentId: props.agentId, lead: !subagent() })
      : NO_BLOCKS,
  );
  const available = createMemo(() => {
    const view = session.view();
    const keys = view.contextKeys;
    if (!keys?.size || subagent()) return allBlocks();
    return conversationOf(view, { agentId: props.agentId, lead: true }, true);
  });

  const slot = createMemo(
    () => {
      const task = props.task;
      const key = `scroll:${props.agentId}`;
      return { task, key, saved: readingPlace(ui.place(task, key)) };
    },
    { equals: (a, b) => a.task === b.task && a.key === b.key },
  );
  const missingPlace = createMemo(() => {
    if (!session.hasOlder()) return false;
    const saved = slot().saved;
    return (
      subagent() ||
      !available().length ||
      (saved !== undefined && !available().some((block) => block.key === saved.first))
    );
  });
  const [failedPlace, setFailedPlace] = createSignal<ReturnType<typeof slot>>();
  const waitingForPlace = () => missingPlace() && failedPlace() !== slot();
  createEffect(
    () => (waitingForPlace() ? slot() : undefined),
    (place) => {
      if (!place) return;
      void session.loadOlder().then((loaded) => {
        if (!loaded && place === slot()) setFailedPlace(place);
      });
    },
  );
  const blocks = createMemo(() => (waitingForPlace() ? NO_BLOCKS : available()));
  const names: Names = {
    of: (sessionOf, agentOf) => {
      if (agentOf === null) return "You";
      const agent = props.team.model().agents.find((one) => one.sessionId === sessionOf);
      return agent?.name ?? "an agent";
    },
    color: (sessionOf, agentOf) => {
      if (agentOf === null) return "var(--c-accent)";
      const agent = props.team.model().agents.find((one) => one.sessionId === sessionOf);
      return agent === undefined ? "var(--c-muted)" : agentColor(agent);
    },
  };

  const reach = () => reachOf(member(), props.agentId, member()?.name);
  // Until the team is read, nobody knows whether this agent can be written to: the box shows.
  const boxShown = createMemo(() => reach().ok || !props.team.loaded());
  const reportShown = useContext(BoxShownContext);
  createEffect(boxShown, (shown) => {
    reportShown?.(shown);
    return () => reportShown?.(false);
  });
  const stop = createMemo(() => {
    const agent = member();
    const reason = subagent() ? undefined : stopOf(session.view());
    return agent && reason ? { agent, reason } : undefined;
  });

  // The list follows the newest only while the user reads the end of it.
  let end: HTMLDivElement | undefined;
  // What waits for the user (questions, permission requests), oldest first, and its card.
  const waiting = createMemo(() =>
    allBlocks().filter(
      (block): block is Asked =>
        (block.kind === "question" || block.kind === "permission") &&
        block.outcome.state === "pending",
    ),
  );
  let waitingBox: HTMLDivElement | undefined;
  // They are asked one at a time. The place of the one shown counts those of the same series
  // already answered: a series is everything asked since nothing waited, for this agent.
  const series = { agent: "", keys: new Set<string>() };
  const place = createMemo(() => {
    const keys = waiting().map((block) => block.key);
    if (keys.length === 0 || series.agent !== props.agentId) series.keys.clear();
    series.agent = props.agentId;
    for (const key of keys) series.keys.add(key);
    return { at: series.keys.size - keys.length + 1, of: series.keys.size };
  });
  // A component, so that a list reads its block in a tracked scope.
  const Ask = (asked: { block: Asked }) => (
    <Show
      when={asked.block.kind === "question" ? asked.block : undefined}
      fallback={
        <Show when={asked.block.kind === "permission" ? asked.block : undefined}>
          {(block) => (
            <PermissionCard
              block={block()}
              sessionId={sessionId() ?? ""}
              askedBy={name()}
              paired={props.paired}
            />
          )}
        </Show>
      }
    >
      {(block) => (
        <QuestionCard
          block={block()}
          sessionId={sessionId() ?? ""}
          askedBy={name()}
          paired={props.paired}
        />
      )}
    </Show>
  );
  let stick = true;
  // Whether the list moved since the New mark was found: before that, the mark seen at the
  // top of a list that is still on its way to the end is not a mark the user saw.
  let scrolled = false;
  // Whether the user reads away from the end of the list: the "Bottom" pill shows then.
  const [away, setAway] = createSignal(false);
  const history = createConversationWindow(blocks, slot);
  let olderButton: HTMLButtonElement | undefined;
  let lastTop = 0;
  let frame: number | undefined;
  let paging: ReturnType<typeof slot> | undefined;
  const showOlder = async () => {
    const place = slot();
    if (paging === place) return;
    if (!end) return;
    const scroller = scrollerOf(end);
    const top = scroller.getBoundingClientRect().top;
    let anchor = olderButton?.nextElementSibling;
    while (anchor?.nextElementSibling && anchor.getBoundingClientRect().bottom < top)
      anchor = anchor.nextElementSibling;
    const height = scroller.scrollHeight;
    const before = anchor?.getBoundingClientRect().top;
    stick = false;
    if (!history.hasOlder() && session.hasOlder()) {
      paging = place;
      const loaded = await session.loadOlder();
      if (paging === place) paging = undefined;
      if (!loaded || place !== slot()) return;
    }
    if (history.hasOlder()) history.showOlder();
    onSettled(() => {
      if (before === undefined || place !== slot()) return;
      const shift = anchor?.isConnected
        ? anchor.getBoundingClientRect().top - before
        : scroller.scrollHeight - height;
      scroller.scrollTop += shift;
      lastTop = scroller.scrollTop;
    });
  };
  const scrollToEnd = () => {
    if (!end) return;
    const scroller = scrollerOf(end);
    if (frame !== undefined) cancelAnimationFrame(frame);
    frame = requestAnimationFrame(() => {
      if (!stick) return;
      scroller.scrollTop = scroller.scrollHeight;
      lastTop = scroller.scrollTop;
    });
  };
  /** Back to the end of the list, which follows the newest again. */
  const goToEnd = () => {
    stick = true;
    setAway(false);
    scrollToEnd();
  };
  let restored = false;
  createEffect(slot, ({ task, key }) => {
    if (!end) return;
    restored = false;
    stick = true;
    setAway(false);
    const scroller = scrollerOf(end);
    lastTop = scroller.scrollTop;
    let saving: ReturnType<typeof setTimeout> | undefined;
    let place: string | undefined;
    const savePlace = () => {
      clearTimeout(saving);
      ui.setPlace(task, key, place);
    };
    // Only the user moving up stops the following: new content and the list's own jump to
    // the end only ever move down.
    const onScroll = () => {
      if (!restored) return;
      scrolled = true;
      const top = scroller.scrollTop;
      const following = atEnd(scroller);
      setAway(!following);
      if (following) stick = true;
      else if (top < lastTop) {
        stick = false;
        if (top <= LOAD_OLDER_AT) void showOlder();
      }
      lastTop = top;
      place = stick ? undefined : history.place(top);
      clearTimeout(saving);
      saving = setTimeout(savePlace, 300);
    };
    scroller.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      scroller.removeEventListener("scroll", onScroll);
      if (frame !== undefined) cancelAnimationFrame(frame);
      if (saving !== undefined) savePlace();
    };
  });
  // The New mark: where the last visit of this conversation ended, when this visit finds more.
  // Decided once per visit, when the replay is complete; what arrives after that is read as it
  // comes, and the last block shown is kept as the end of this visit.
  const [marked, setMarked] = createSignal<{ visit: string; from?: string; previous?: string }>();
  const visit = () => `${props.task}/${props.agentId}`;
  const newFrom = () => (marked()?.visit === visit() ? marked()?.from : undefined);
  const missingSeen = () => (marked()?.visit === visit() ? marked()?.previous : undefined);
  let decided = "";
  createEffect(
    () => ({
      visit: visit(),
      task: props.task,
      key: `seen:${props.agentId}`,
      ready: session.caughtUp(),
      older: session.hasOlder(),
      previous: missingSeen(),
      shown: blocks(),
    }),
    (now) => {
      const last = now.shown.at(-1);
      if (!now.ready || last === undefined) return;
      if (decided !== now.visit) {
        decided = now.visit;
        scrolled = false;
        setSeenIn("");
        const seen = ui.place(now.task, now.key);
        const left = now.shown.findIndex((block) => block.key === seen);
        const from = left === -1 ? undefined : now.shown[left + 1]?.key;
        const previous = left === -1 && now.older ? seen : undefined;
        setMarked({ visit: now.visit, from, previous });
      } else if (now.previous && !now.older) {
        const left = now.shown.findIndex((block) => block.key === now.previous);
        setMarked({ visit: now.visit, from: left < 0 ? undefined : now.shown[left + 1]?.key });
      }
      // A hidden tab reads nothing: what it gets stays new.
      if (document.visibilityState === "visible") ui.setPlace(now.task, now.key, last.key);
    },
  );
  // The "Jump to new" pill: shown while the mark is off screen, and not any more once it has
  // been on screen in this visit. `side` says where the mark is, for the arrow.
  const [side, setSide] = createSignal<"above" | "below">();
  const [seenIn, setSeenIn] = createSignal("");
  const pill = createMemo(() =>
    missingSeen() ? "above" : newFrom() !== undefined && seenIn() !== visit() ? side() : undefined,
  );
  const markOf = () => end?.parentElement?.querySelector<HTMLElement>('[data-part="new-mark"]');
  // Watched again when the blocks change: a streamed block can draw its mark anew.
  createEffect(
    () => ({ from: newFrom(), shown: history.shown() }),
    ({ from }) => {
      if (from === undefined) {
        setSide(undefined);
        return;
      }
      const mark = markOf();
      if (!end || !mark) {
        setSide("above");
        return;
      }
      const scroller = scrollerOf(end);
      // The page itself scrolls on a phone: its viewport is the observer's null root.
      const watcher = new IntersectionObserver(
        (entries) => {
          const entry = entries.at(-1);
          if (!entry) return;
          if (entry.isIntersecting) {
            setSide(undefined);
            if (scrolled) setSeenIn(visit());
          } else {
            setSide(
              entry.boundingClientRect.top < (entry.rootBounds?.top ?? 0) ? "above" : "below",
            );
          }
        },
        { root: scroller === document.scrollingElement ? null : scroller },
      );
      watcher.observe(mark);
      return () => watcher.disconnect();
    },
  );
  const jumpToNew = async () => {
    const place = slot();
    const previous = missingSeen();
    let from = newFrom();
    if (previous) {
      if (!(await session.loadOlder()) || place !== slot()) return;
      const left = blocks().findIndex((block) => block.key === previous);
      from = left < 0 ? undefined : blocks()[left + 1]?.key;
    }
    if (from === undefined) return;
    stick = false;
    setSeenIn(visit());
    history.reveal(from);
    onSettled(() => markOf()?.scrollIntoView({ block: "start" }));
  };
  const dismissNew = () => {
    setMarked({ visit: visit(), from: undefined });
    goToEnd();
  };
  createEffect(
    () => ({ shown: blocks(), saved: slot().saved }),
    ({ shown, saved }) => {
      if (!end || shown.length === 0) return;
      if (!restored) {
        restored = true;
        if (saved) {
          stick = false;
          const scroller = scrollerOf(end);
          frame = requestAnimationFrame(() => {
            scroller.scrollTop = saved.top;
            lastTop = scroller.scrollTop;
            stick = atEnd(scroller);
            setAway(!stick);
          });
          return;
        }
      }
      if (stick) scrollToEnd();
    },
  );

  const draft = createDraft(() => `chat:${props.agentId}`);
  const [sending, setSending] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();
  const staging = createStaging(api);
  // The files are staged for this agent's session: another agent's box starts empty.
  createEffect(
    () => props.agentId,
    () => staging.discard(),
  );
  // Taking queued messages back into the box (the "Messages" semantics in
  // `calin-proto/src/api.rs`): Arrow up takes every one Calin still holds, its pencil button one.
  let box: HTMLTextAreaElement | undefined;
  const [taking, setTaking] = createSignal(false);
  // Said in a muted line: the agent got the message meanwhile, which is no failure.
  const [handed, setHanded] = createSignal<string | undefined>();
  const editable = () =>
    allBlocks().filter((block): block is UserBlock => block.kind === "user" && block.editable);
  const recall = (messages: readonly UserBlock[]) => {
    const id = sessionId();
    if (id === undefined || messages.length === 0 || taking()) return;
    setTaking(true);
    setHanded(undefined);
    setProblem(undefined);
    void takeBack(
      api,
      id,
      messages.map((message) => message.id),
    ).then((taken) => {
      if (taken.back.length > 0) {
        draft.set(joinedDraft(draft.text(), taken.back));
        staging.restore(taken.back.flatMap((message) => message.attachments));
        // The caret after what the box holds now, as if it had just been typed.
        setTimeout(() => {
          const end = box?.value.length ?? 0;
          box?.focus();
          box?.setSelectionRange(end, end);
        });
      }
      if (taken.handed > 0) {
        setHanded(
          taken.back.length === 0
            ? "The agent already has it: it stays sent."
            : "The agent already had some of them: they stay sent.",
        );
      }
      if (taken.failed !== undefined) setProblem(`Not taken back: ${taken.failed}`);
      setTaking(false);
    });
  };

  // A message may be files alone (workspace spec, section 1).
  const sendable = () =>
    (draft.text().trim() !== "" || staging.ids().length > 0) &&
    !staging.uploading() &&
    !sending() &&
    !settings()?.model.busy() &&
    !settings()?.effort.busy();
  const send = () => {
    const text = draft.text().trim();
    const id = sessionId();
    const attachments = staging.ids();
    if (!sendable() || id === undefined || !reach().ok) return;
    setSending(true);
    setProblem(undefined);
    setHanded(undefined);
    stick = true;
    const deliver = () =>
      followUp.send(id, attachments.length === 0 ? { text } : { text, attachments });
    const sent =
      sessions.get(props.task)?.archived === true
        ? sessions.setArchived(props.task, false).then(deliver)
        : deliver();
    sent.then(
      (accepted) => {
        if (accepted) {
          draft.clear();
          staging.clear();
        }
        setSending(false);
      },
      (error: unknown) => {
        setProblem(`Not sent: ${messageOf(error)}`);
        setSending(false);
      },
    );
  };

  // A lead at work can be interrupted; a subagent's turn is its lead's, so it shows none.
  const interruptible = () => {
    const status = sessions.get(sessionId() ?? "")?.status;
    return (
      !subagent() && member()?.state === "working" && status !== undefined && canInterrupt(status)
    );
  };
  const [interrupting, setInterrupting] = createSignal(false);
  const interrupt = () => {
    const id = sessionId();
    if (id === undefined || interrupting()) return;
    setInterrupting(true);
    setProblem(undefined);
    // The session rests once the agent has ended its turn: the task list's socket says so.
    api.interruptSession(id).then(
      () => setInterrupting(false),
      (error: unknown) => {
        setProblem(`Not interrupted: ${messageOf(error)}`);
        setInterrupting(false);
      },
    );
  };

  return (
    <div class="flex h-full flex-col">
      <followUp.Prompt />
      <div
        data-part="agent-header"
        class="flex flex-none flex-wrap items-center gap-2 border-b border-line px-4 py-2"
      >
        {/* No way back here: the Flow tab of the task's tools returns to the graph. */}
        <span class="inline-block size-2 flex-none rounded-full" style={{ background: color() }} />
        <span class="min-w-0 font-medium break-words" style={{ color: color() }}>
          {name()}
        </span>
        <Show when={member()}>
          {(agent) => (
            <span class="min-w-0 text-small wrap-anywhere text-muted">{runsOn(agent())}</span>
          )}
        </Show>
        <ActiveDuration time={activeTime()} class="text-small text-muted" />
        <Show when={context()}>{(usage) => <ContextBadge usage={usage()} />}</Show>
        <span class="flex-1" />
        <Show when={background().length > 0}>
          <Tooltip text={background().join("\n")}>
            <span data-part="background" class="max-w-full truncate text-small text-muted">
              {background().length} in background: {background().join(", ")}
            </span>
          </Tooltip>
        </Show>
      </div>
      <div
        role="region"
        aria-label="Conversation"
        tabindex="0"
        class="flex flex-col gap-3 p-4 desk:min-h-0 desk:flex-1 desk:overflow-y-auto"
      >
        <Show when={props.team.loaded() && sessionId() === undefined}>
          <p class="m-0 text-muted">This agent is not part of this task.</p>
        </Show>
        <Show when={sessionId() !== undefined && (!session.caughtUp() || waitingForPlace())}>
          <p class="m-0 text-muted">Reading the conversation…</p>
        </Show>
        <Show when={session.caughtUp() && !waitingForPlace() && blocks().length === 0}>
          <p class="m-0 text-muted">Nothing said yet.</p>
        </Show>
        <Show when={history.hasOlder() || (session.hasOlder() && !waitingForPlace())}>
          <button
            type="button"
            data-part="show-older"
            ref={(element) => (olderButton = element)}
            class="min-h-11 flex-none self-center rounded-small px-3 text-small text-accent hover:bg-selected"
            onClick={(event) => {
              event.currentTarget.parentElement?.focus({ preventScroll: true });
              void showOlder();
            }}
          >
            Show older messages
          </button>
        </Show>
        <PathIndexContext value={pathIndex}>
          <Blocks
            blocks={history.shown()}
            agentName={name()}
            agentColor={color()}
            names={names}
            sessionId={sessionId() ?? ""}
            deletedAttachments={session.view().deletedAttachments}
            newFrom={newFrom()}
            onEditQueued={reach().ok ? (block) => recall([block]) : undefined}
            asks={(block) => (
              // What still waits is drawn above the message box (below): here, a line says so.
              <Show when={block.outcome.state === "pending"} fallback={<Ask block={block} />}>
                <a
                  href="#waiting-for-you"
                  data-part="asked-below"
                  class="px-1 text-small"
                  style={{ color: "var(--c-state-question)" }}
                  onClick={(event) => {
                    event.preventDefault();
                    waitingBox?.scrollIntoView({ block: "nearest" });
                    waitingBox?.querySelector<HTMLElement>("button, textarea")?.focus();
                  }}
                >
                  {block.kind === "question" ? "Question" : "Permission request"} from {name()}:
                  answer it below ↓
                </a>
              </Show>
            )}
          />
        </PathIndexContext>
        <Show when={stop()}>
          {(stopped) => (
            <ResumeCard
              sessionId={stopped().agent.sessionId}
              stop={stopped().reason}
              agentName={name()}
              runner={stopped().agent.runner}
              model={stopped().agent.model}
              paired={props.paired}
              archived={props.archived}
              resumeAt={session.view().resumeAt}
            />
          )}
        </Show>
        <div ref={(element) => (end = element)} />
      </div>
      <div class="sticky bottom-0 flex flex-none flex-col gap-2 border-t border-line bg-window px-4 py-3">
        {/* Just above the message box, over the end of the list. */}
        <div class="absolute bottom-full left-1/2 z-10 mb-2 flex -translate-x-1/2 items-center gap-2">
          <Show when={pill()}>
            {(where) => (
              <div data-part="jump-to-new" class={PILL}>
                <IconButton
                  icon={where() === "above" ? "jumpUp" : "jumpDown"}
                  label="Jump to new messages"
                  tooltipPlacement="above"
                  class="px-2 whitespace-nowrap text-text"
                  onClick={jumpToNew}
                >
                  Jump to new
                </IconButton>
                <IconButton
                  icon="close"
                  label="Dismiss new messages mark"
                  tooltipPlacement="above"
                  onClick={dismissNew}
                />
              </div>
            )}
          </Show>
          <Show when={away()}>
            <div data-part="go-to-bottom" class={PILL}>
              <IconButton
                icon="jumpDown"
                label="Go to the bottom"
                tooltipPlacement="above"
                class="px-2 whitespace-nowrap text-text"
                onClick={goToEnd}
              >
                Bottom
              </IconButton>
            </div>
          </Show>
        </div>
        {/* What waits for the user stays here, just above the message box: in the conversation
            later messages would push it out of sight. A long one (a plan) scrolls in its half
            of the screen. */}
        <Show when={waiting()[0]}>
          {(first) => (
            <div
              id="waiting-for-you"
              data-part="waiting"
              ref={(element) => (waitingBox = element)}
              class="flex max-h-[50vh] flex-col gap-1 overflow-y-auto"
            >
              {/* One at a time, oldest first: the others follow as each is answered. */}
              <Show when={place().of > 1}>
                <span data-part="waiting-place" class="px-1 text-small text-muted">
                  {place().at} of {place().of}
                </span>
              </Show>
              <Ask block={first()} />
            </div>
          )}
        </Show>
        <Show when={member()}>
          {(agent) => (
            <span class="flex items-center gap-2 text-small text-muted">
              <StateIcon state={agent().state} />
              <StateLabel state={agent().state} />
              <Show when={interruptible()}>
                <IconButton
                  icon="interrupt"
                  label="Interrupt the turn"
                  tooltip={`Interrupt: ${name()} ends its current turn`}
                  variant="boxed"
                  tooltipPlacement="above"
                  disabled={interrupting()}
                  onClick={interrupt}
                />
              </Show>
            </span>
          )}
        </Show>
        <Show
          when={boxShown()}
          fallback={
            <Card who="This agent cannot be written to" color="var(--c-muted)">
              <span class="text-small">{(reach() as { why: string }).why}</span>
              <Show when={member()?.agentId}>
                {(lead) => (
                  <a href={props.agentHref(lead())} class="text-small text-accent">
                    Open {member()?.name}
                  </a>
                )}
              </Show>
            </Card>
          }
        >
          <ComposerBox
            staging={staging}
            resizable
            tools={
              <Show when={member()}>
                {(agent) => (
                  <Show when={settings()} keyed>
                    {(actions) => <AgentSettings actions={actions} agent={agent()} />}
                  </Show>
                )}
              </Show>
            }
            actions={
              <>
                <TaskStop task={props.task} />
                <IconButton
                  icon="send"
                  label="Send"
                  shortcut={SEND_KEYS}
                  variant="primary"
                  tooltipPlacement="above"
                  disabled={!sendable()}
                  onClick={send}
                />
              </>
            }
          >
            <Composer
              label={`Message ${name()}`}
              value={draft.text()}
              onInput={draft.set}
              onSend={send}
              onPaste={staging.onPaste}
              onRecall={() => recall(editable())}
              boxRef={(element) => (box = element)}
            />
          </ComposerBox>
        </Show>
        <Show when={reach().ok}>
          <NotPaired paired={props.paired} />
        </Show>
        <Show when={handed()}>
          {(text) => (
            <p data-part="taken-back" class="m-0 text-small text-muted">
              {text()}
            </p>
          )}
        </Show>
        <Show when={problem()}>
          {(text) => (
            <p role="alert" class="m-0 text-small text-error">
              {text()}
            </p>
          )}
        </Show>
      </div>
    </div>
  );
}
