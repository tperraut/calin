import { useNavigate } from "@solidjs/router";
import { createSignal, For, onSettled, Show, useContext } from "solid-js";
import type { ImpactReport } from "@calin/client/gen/ImpactReport";
import type { LinkedSession } from "@calin/client/gen/LinkedSession";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import { errorMessage } from "../lib/errors";
import { createRequest } from "../lib/request";
import { sessionPath } from "../panels/registry";
import { AppContext } from "../state/app";
import { SessionStatusBadge } from "./Badge";
import { Markdown } from "./Markdown";
import { WorkPanel } from "./WorkPanel";

// Impact reports of a pull request (GitHub work spec, section 6): sessions
// started with a built-in prompt, the repo read only, whose last text is the
// report. Rendered here; posted as a comment only by a click.

/** How often a report still being written is read again. */
const POLL_MS = 3000;

/** Whether the agent may still write the report: then it is read again. */
const stillWriting = (report: ImpactReport): boolean =>
  report.markdown === null || report.status === "running" || report.status === "queued";

/** The report a session writes, read every `POLL_MS` until it is written and the session rests. */
function createReport(sessionId: () => string) {
  const app = useContext(AppContext);
  const [report, setReport] = createSignal<ImpactReport>();
  const [failure, setFailure] = createSignal<string>();
  onSettled(() => {
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const read = (): void => {
      app.work.getImpactReport(sessionId()).then(
        (found) => {
          if (stopped) return;
          setReport(found);
          setFailure(undefined);
          if (stillWriting(found)) timer = setTimeout(read, POLL_MS);
        },
        (reason: unknown) => !stopped && setFailure(errorMessage(reason)),
      );
    };
    read();
    return () => {
      stopped = true;
      if (timer !== undefined) clearTimeout(timer);
    };
  });
  return { report, failure };
}

function ReportPanel(props: { session: LinkedSession; detail: PullRequestDetail }) {
  const app = useContext(AppContext);
  const { report, failure } = createReport(() => props.session.session_id);
  const [posted, setPosted] = createSignal(false);

  const post = createRequest(async () => {
    const markdown = report()?.markdown;
    if (!markdown) return;
    const pull = props.detail.pull_request;
    await app.work.commentWork(pull.repo_id, "pull_request", pull.number, markdown);
    setPosted(true);
  });

  return (
    <li
      class="flex flex-col gap-3 rounded-md border border-line bg-bg p-3"
      data-part="impact-report"
    >
      <p class="flex flex-wrap items-center gap-2 text-xs text-muted">
        <a
          href={sessionPath(props.session.session_id)}
          class="font-medium text-fg hover:text-accent"
        >
          {props.session.title}
        </a>
        <SessionStatusBadge status={report()?.status ?? props.session.status} />
      </p>
      <Show when={failure()}>
        {(message) => (
          <p role="alert" class="text-xs text-tone-danger">
            {message()}
          </p>
        )}
      </Show>
      <Show
        when={report()?.markdown}
        fallback={<p class="text-sm text-muted">The agent is writing the report…</p>}
      >
        {(markdown) => (
          <>
            <div class="text-sm">
              <Markdown text={markdown()} />
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <Show
                when={!posted()}
                fallback={<span class="text-xs text-muted">Posted on the pull request</span>}
              >
                <button
                  type="button"
                  class="btn px-3 text-sm"
                  disabled={post.busy()}
                  onClick={() => void post.run()}
                >
                  {post.busy() ? "Posting…" : "Post as a comment"}
                </button>
              </Show>
              <Show when={post.error()}>
                {(message) => (
                  <span role="alert" class="text-xs text-tone-danger">
                    {message()}
                  </span>
                )}
              </Show>
            </div>
          </>
        )}
      </Show>
    </li>
  );
}

/** The pull request's impact reports, and the button that starts one. */
export function ImpactReports(props: { detail: PullRequestDetail }) {
  const app = useContext(AppContext);
  const navigate = useNavigate();
  const reports = () =>
    props.detail.pull_request.sessions.filter((session) => session.origin === "impact");
  const start = createRequest(async () => {
    const pull = props.detail.pull_request;
    const started = await app.work.startImpactReport(pull.repo_id, pull.number, {});
    navigate(sessionPath(started.session.id));
  });
  return (
    <WorkPanel
      title="Impact reports"
      count={String(reports().length)}
      part="impact-reports"
      aside={
        <button
          type="button"
          class="btn px-3"
          disabled={start.busy()}
          onClick={() => void start.run()}
          title="An agent reads the change, the repo read only, and writes what it affects, its risks and what to test"
        >
          {start.busy() ? "Starting…" : "Impact report"}
        </button>
      }
    >
      <div class="flex flex-col gap-2">
        <Show when={start.error()}>
          {(message) => (
            <p role="alert" class="text-xs text-tone-danger">
              {message()}
            </p>
          )}
        </Show>
        <Show
          when={reports().length > 0}
          fallback={
            <p class="text-sm text-muted">
              None yet. An impact report says what the change affects, for whom, its risks and what
              to test.
            </p>
          }
        >
          <ul class="flex flex-col gap-2">
            <For each={reports()} keyed={(one) => one.session_id}>
              {(one) => <ReportPanel session={one()} detail={props.detail} />}
            </For>
          </ul>
        </Show>
      </div>
    </WorkPanel>
  );
}
