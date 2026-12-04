import { createSignal, createUniqueId, For, onSettled, Show, useContext } from "solid-js";
import type { LinkedSession } from "@calin/client/gen/LinkedSession";
import type { WorkKind } from "@calin/client/gen/WorkKind";
import type { WorkLink } from "@calin/client/gen/WorkLink";
import type { WorkRef } from "@calin/client/gen/WorkRef";
import { canUnlink, linkWords, originWords } from "@calin/client/links";
import { createRequest } from "../lib/request";
import { onFormSubmit } from "../lib/submit";
import { itemNumber, workItemPath } from "../lib/work";
import { sessionPath } from "../panels/registry";
import { AppContext } from "../state/app";
import { Icon } from "./Icon";
import { Popover } from "./Popover";

// Linking by hand (GitHub work spec, section 1): from a session to an issue or a pull request,
// and from an issue or a pull request to a session. A link changes nothing outside Calin.

function Failure(props: { message: string | undefined }) {
  return (
    <Show when={props.message}>
      {(message) => (
        <p role="alert" class="text-xs wrap-break-word text-tone-danger">
          {message()}
        </p>
      )}
    </Show>
  );
}

function UnlinkButton(props: { label: string; onUnlink: () => Promise<void> }) {
  const unlink = createRequest(() => props.onUnlink());
  return (
    <>
      <button
        type="button"
        class="btn btn-ghost shrink-0 px-2 text-xs"
        aria-label={props.label}
        title={props.label}
        disabled={unlink.busy()}
        onClick={() => void unlink.run()}
      >
        Unlink
      </button>
      <Failure message={unlink.error()} />
    </>
  );
}

const kinds: readonly { id: WorkKind; label: string }[] = [
  { id: "issue", label: "Issue" },
  { id: "pull_request", label: "Pull request" },
];

/** The form that links the session to an issue or a pull request of a repo of the catalog. */
/** The repos a link can name, and the one chosen: the default until the reader picks another. */
function createRepoChoice(defaultRepo: string | undefined) {
  const app = useContext(AppContext);
  const [repo, setRepo] = createSignal(defaultRepo ?? "");
  // The catalog is read once a screen asks for it; the session page does not otherwise.
  onSettled(() => app.loadRepos());
  const repos = () => {
    const registry = app.repos();
    return registry.status === "ready" ? registry.repos.filter((one) => one.available) : [];
  };
  const chosen = () => repo() || repos()[0]?.id || "";
  return { repos, chosen, choose: setRepo };
}

/** The form that links the session to an issue or a pull request of a repo of the catalog. */
function LinkForm(props: { sessionId: string; defaultRepo: string | undefined }) {
  const app = useContext(AppContext);
  const repo = createRepoChoice(props.defaultRepo);
  const [kind, setKind] = createSignal<WorkKind>("issue");
  const [number, setNumber] = createSignal("");
  const ids = { repo: createUniqueId(), number: createUniqueId() };
  const link = createRequest(async () => {
    // "#12" or "12".
    const wanted = itemNumber(number().trim().replace(/^#/, ""));
    if (wanted === undefined) throw new Error("Type the number of the issue or pull request.");
    await app.work.linkWork(props.sessionId, {
      repo_id: repo.chosen(),
      kind: kind(),
      number: wanted,
    });
    setNumber("");
  });
  return (
    <form
      class="flex flex-col gap-3 border-t border-line pt-3"
      aria-label="Link an issue or a pull request"
      onSubmit={onFormSubmit(() => link.run())}
    >
      <div class="flex flex-col gap-1">
        <label for={ids.repo} class="text-xs font-medium text-muted">
          Repo
        </label>
        <select
          id={ids.repo}
          class="field h-11 px-2 lg:h-9"
          value={repo.chosen()}
          onChange={(event) => repo.choose(event.currentTarget.value)}
        >
          <For each={repo.repos()}>{(one) => <option value={one.id}>{one.name}</option>}</For>
        </select>
      </div>
      <fieldset class="flex flex-col gap-1">
        <legend class="mb-1 text-xs font-medium text-muted">What</legend>
        <div class="grid grid-cols-2 gap-2">
          <For each={kinds}>
            {(one) => (
              <label class="choice flex min-h-11 items-center gap-2 px-3 text-sm">
                <input
                  type="radio"
                  name={`${ids.repo}-kind`}
                  value={one.id}
                  checked={kind() === one.id}
                  onChange={() => setKind(one.id)}
                />
                {one.label}
              </label>
            )}
          </For>
        </div>
      </fieldset>
      <div class="flex flex-col gap-1">
        <label for={ids.number} class="text-xs font-medium text-muted">
          Number
        </label>
        <div class="flex gap-2">
          <input
            id={ids.number}
            class="field h-11 w-28 px-3 font-mono lg:h-9"
            inputmode="numeric"
            autocomplete="off"
            placeholder="#12"
            value={number()}
            onInput={(event) => setNumber(event.currentTarget.value)}
          />
          <button
            type="submit"
            class="btn px-3"
            disabled={link.busy() || repo.chosen() === "" || number().trim() === ""}
          >
            {link.busy() ? "Linking…" : "Link"}
          </button>
        </div>
      </div>
      <Failure message={link.error()} />
    </form>
  );
}

/**
 * The session's links, in a popover from its header: each with how it came to be, Unlink for
 * what the user or a branch linked, and the form to link another by hand.
 */
export function SessionLinks(props: {
  sessionId: string;
  links: readonly WorkLink[];
  /** The repo the form starts on: the session's primary one. */
  defaultRepo: string | undefined;
}) {
  const app = useContext(AppContext);
  const count = () => props.links.length;
  return (
    <Popover
      label="Links"
      triggerLabel={count() > 0 ? `Links: ${count()}` : "Link an issue or a pull request"}
      trigger={
        <span class="inline-flex items-center gap-1">
          <Icon name="link" class="size-3.5" />
          {count() > 0 ? String(count()) : "Link…"}
        </span>
      }
      triggerClass="btn btn-ghost -my-2.5 px-2 text-xs"
      wide
    >
      {() => (
        <div class="flex flex-col gap-3 p-3 text-sm" data-part="session-links">
          <Show
            when={props.links.length > 0}
            fallback={<p class="text-muted">No issue or pull request is linked yet.</p>}
          >
            <ul class="flex flex-col divide-y divide-line">
              <For each={props.links}>
                {(link) => (
                  <li class="flex min-w-0 items-center gap-2 py-1">
                    <a
                      href={workItemPath(link.repo_id, link.kind, link.number)}
                      class="flex min-h-11 min-w-0 flex-1 items-center gap-1.5 -outline-offset-2 hover:text-fg lg:min-h-9"
                      title={linkWords(link)}
                    >
                      <Icon
                        name={link.kind === "issue" ? "issue" : "pullRequest"}
                        class="size-3.5 shrink-0 text-muted"
                      />
                      <span class="font-mono text-xs">#{link.number}</span>
                      <span class="min-w-0 truncate">{link.title}</span>
                    </a>
                    <span class="shrink-0 text-xs text-muted">{originWords[link.origin]}</span>
                    <Show when={canUnlink(link.origin)}>
                      <UnlinkButton
                        label={`Unlink ${linkWords(link)}`}
                        onUnlink={() => app.work.unlinkWork(props.sessionId, link)}
                      />
                    </Show>
                  </li>
                )}
              </For>
            </ul>
          </Show>
          <LinkForm sessionId={props.sessionId} defaultRepo={props.defaultRepo} />
        </div>
      )}
    </Popover>
  );
}

const over = new Set(["done", "failed", "cancelled"]);

/**
 * An issue's or a pull request's sessions, with Unlink for what the user or a branch linked,
 * and a popover to link another session to it.
 */
export function ItemSessionLinks(props: {
  item: WorkRef;
  sessions: readonly LinkedSession[];
  onChanged: () => void;
}) {
  const app = useContext(AppContext);
  const id = createUniqueId();
  const linked = () => new Set(props.sessions.map((one) => one.session_id));
  const candidates = () =>
    app
      .sessions()
      .filter((session) => !over.has(session.status) && !linked().has(session.id))
      .slice(0, 50);
  const [chosen, setChosen] = createSignal("");
  const pick = () => chosen() || candidates()[0]?.id || "";
  const link = createRequest(async () => {
    await app.work.linkWork(pick(), props.item);
    setChosen("");
    props.onChanged();
  });
  return (
    <div class="flex flex-col gap-2" data-part="item-sessions">
      <Show
        when={props.sessions.length > 0}
        fallback={<p class="text-sm text-muted">No session is linked to it.</p>}
      >
        <ul class="-mt-1.5 flex flex-col divide-y divide-line">
          <For each={props.sessions}>
            {(one) => (
              <li class="flex min-w-0 items-center gap-2 py-1.5">
                <a
                  href={sessionPath(one.session_id)}
                  class="flex min-h-11 min-w-0 flex-1 flex-col justify-center -outline-offset-2 hover:text-accent lg:min-h-9"
                  title={one.title}
                >
                  <span class="truncate text-sm">{one.title}</span>
                  <span class="text-xs text-muted">{originWords[one.origin]}</span>
                </a>
                <Show when={canUnlink(one.origin)}>
                  <UnlinkButton
                    label={`Unlink the session ${one.title}`}
                    onUnlink={async () => {
                      await app.work.unlinkWork(one.session_id, props.item);
                      props.onChanged();
                    }}
                  />
                </Show>
              </li>
            )}
          </For>
        </ul>
      </Show>
      <Popover
        label="Link to a session"
        trigger={
          <span class="inline-flex items-center gap-1.5">
            <Icon name="link" class="size-3.5" />
            Link to a session…
          </span>
        }
        triggerClass="btn self-start px-3 text-sm"
      >
        {(close) => (
          <form
            class="flex flex-col gap-3 p-3 text-sm"
            aria-label="Link to a session"
            onSubmit={onFormSubmit(async () => {
              await link.run();
              if (link.error() === undefined) close();
            })}
          >
            <Show
              when={candidates().length > 0}
              fallback={<p class="text-muted">No session that is not over is left to link.</p>}
            >
              <label for={id} class="text-xs font-medium text-muted">
                Session
              </label>
              <select
                id={id}
                class="field h-11 px-2 lg:h-9"
                value={pick()}
                onChange={(event) => setChosen(event.currentTarget.value)}
              >
                <For each={candidates()}>
                  {(session) => <option value={session.id}>{session.title}</option>}
                </For>
              </select>
              <button type="submit" class="btn self-start px-3" disabled={link.busy()}>
                {link.busy() ? "Linking…" : "Link"}
              </button>
            </Show>
            <Failure message={link.error()} />
          </form>
        )}
      </Popover>
    </div>
  );
}
