import { For, Show } from "solid-js";
import type { RepoMode } from "@calin/client/gen/RepoMode";
import type { Session } from "@calin/client/gen/Session";
import type { SessionRepoSummary } from "@calin/client/gen/SessionRepoSummary";
import type { WorkLink } from "@calin/client/gen/WorkLink";
import { linkWords } from "@calin/client/links";
import { workItemPath } from "../lib/work";
import { listedRepos } from "../state/sessionRepos";
import { Icon, type IconName } from "./Icon";

const chip =
  "inline-flex min-h-11 min-w-11 shrink-0 items-center justify-center gap-1 px-1.5 text-xs font-medium -outline-offset-2";

/**
 * Where a session came from: the issue it was started from, as "#12" linking
 * to the issue on GitHub, and the automation that started it. Nothing for a
 * session started by hand.
 */
export function SessionOrigin(props: { session: Session; class?: string }) {
  return (
    <Show when={props.session.issue !== null || props.session.automation_id !== null}>
      <span class={["flex shrink-0 items-center", props.class]}>
        <Show when={props.session.issue}>
          {(issue) => (
            <a
              href={issue().url}
              target="_blank"
              rel="noopener noreferrer"
              data-part="issue"
              class={chip}
              title={`Issue #${issue().number}: ${issue().title}`}
              aria-label={`Issue #${issue().number}: ${issue().title} (opens GitHub)`}
            >
              <span class="rounded-full border border-line px-2 py-0.5 font-mono text-fg">
                #{issue().number}
              </span>
            </a>
          )}
        </Show>
        <Show when={props.session.automation_id}>
          {(id) => (
            <a
              href={`/automations/${encodeURIComponent(id())}`}
              data-part="automation"
              class={chip}
              title="Started by an automation"
              aria-label="Started by an automation: open it"
            >
              <span class="rounded-full border border-line px-2 py-0.5 text-muted">automation</span>
            </a>
          )}
        </Show>
      </span>
    </Show>
  );
}

/**
 * The issues and pull requests linked by hand or by their branch, as chips
 * with the item's icon and number. The issue the session started from and
 * the pull requests it opened have their own places. Each leads to the item on the Work page.
 */
export function LinkChips(props: { links: readonly WorkLink[]; class?: string }) {
  const shown = () =>
    props.links.filter((link) => link.origin === "user" || link.origin === "branch");
  return (
    <Show when={shown().length > 0}>
      <span class={["flex shrink-0 items-center", props.class]} data-part="links">
        <For each={shown()}>
          {(link) => (
            <a
              href={workItemPath(link.repo_id, link.kind, link.number)}
              class={chip}
              title={linkWords(link)}
              aria-label={`Linked ${linkWords(link)}`}
            >
              <span class="inline-flex items-center gap-1 rounded-full border border-line px-2 py-0.5 font-mono text-fg">
                <Icon name={link.kind === "issue" ? "issue" : "pullRequest"} class="size-3" />#
                {link.number}
              </span>
            </a>
          )}
        </For>
      </span>
    </Show>
  );
}

/** How a repo that is not a worktree is marked: an icon on screen, the words for whoever hears it. */
const modeMarks: Partial<Record<RepoMode, { icon: IconName; words: string }>> = {
  read: { icon: "eye", words: "read only" },
  live: { icon: "pencil", words: "edited in place" },
};

/** A repo's attach mode, when it is not the usual worktree: a small icon, and its words for a screen reader. */
export function RepoModeMark(props: { mode: RepoMode }) {
  return (
    <Show when={modeMarks[props.mode]}>
      {(mark) => (
        <>
          <Icon name={mark().icon} class="size-3 text-muted" />
          <span class="sr-only">, {mark().words}</span>
        </>
      )}
    </Show>
  );
}

/**
 * The repos a session touched, as small chips, the primary one first: as
 * many as there is `room` for, then "+N" naming the rest in its title.
 */
export function SessionRepoChips(props: {
  repos: readonly SessionRepoSummary[];
  room?: number;
  class?: string;
}) {
  const listed = () => listedRepos(props.repos, props.room ?? 2);
  return (
    <Show when={props.repos.length > 0}>
      <ul aria-label="Repos" class={["flex min-w-0 items-center gap-1", props.class]}>
        <For each={listed().shown} keyed={(repo) => repo.id}>
          {(repo) => (
            <li
              class="flex max-w-[8rem] min-w-[2.5rem] items-center gap-1 rounded bg-sunken px-1.5 py-0.5 leading-4"
              title={repo().primary ? `${repo().name} (primary)` : repo().name}
            >
              <span data-part="repo-chip" class="min-w-0 truncate font-medium text-fg">
                {repo().name}
              </span>
              <RepoModeMark mode={repo().mode} />
            </li>
          )}
        </For>
        <Show when={listed().more.length > 0}>
          <li
            data-part="repo-more"
            class="shrink-0 rounded bg-sunken px-1.5 py-0.5 leading-4"
            title={listed()
              .more.map((repo) => repo.name)
              .join(", ")}
          >
            <span aria-hidden="true">+{listed().more.length}</span>
            <span class="sr-only">
              and {listed().more.length} more:{" "}
              {listed()
                .more.map((repo) => repo.name)
                .join(", ")}
            </span>
          </li>
        </Show>
      </ul>
    </Show>
  );
}
