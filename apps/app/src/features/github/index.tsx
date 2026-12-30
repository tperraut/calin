// The GitHub lot's screens: the left panel's GitHub section and the GitHub view. The router and
// the left panel import them from here; nothing else of this folder is imported outside it.
import { useNavigate } from "@solidjs/router";
import { For, Show, createEffect, onSettled, useContext } from "solid-js";
import { GITHUB_LABEL, GITHUB_LISTS, href, type GithubList } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { FormFactorContext } from "../../app/formFactor";
import { PanelSplitter } from "../../app/panels";
import { useAddress } from "../../app/useAddress";
import { Button } from "../../ui/Button";
import { Row } from "../../ui/Row";
import { Section } from "../../ui/Section";
import { Deployments } from "./Deployments";
import { IssuesList } from "./IssuesList";
import { Preview } from "./Preview";
import { Problems } from "./Problems";
import { PullRequestsList } from "./PullRequestsList";
import { WorkDialog } from "./WorkDialog";
import { REFRESH_MS, workStoreOf, type WorkStore } from "./work";

/**
 * Reads the lists now and again every `REFRESH_MS` while the caller is on screen. Every issue
 * is read only while the Issues table shows "All": "Mine" is one cheap search on the server.
 */
function followWork(work: WorkStore, who: string): void {
  const { ui, sessions } = useContext(AppDataContext);
  createEffect(
    () => !ui.listView("issues").mine,
    (every) => {
      work.needEveryIssue(who, every);
      return () => work.needEveryIssue(who, false);
    },
  );
  onSettled(() => {
    void work.refresh();
    const timer = setInterval(() => void work.refresh(), REFRESH_MS);
    // The server read some repo's pull requests and found them changed: the lists follow.
    const stopHearing = sessions.onWorkChanged(() => void work.refreshAfterChange());
    return () => {
      clearInterval(timer);
      stopHearing();
    };
  });
}

/** The left panel's GitHub section: My issues, Pull requests, Deployments, with their counts. */
export function GitHubSection() {
  const { ui, api } = useContext(AppDataContext);
  const address = useAddress();
  const work = workStoreOf(api);
  followWork(work, "left panel");
  const current = () => {
    const here = address();
    return here.view === "github" ? here.list : undefined;
  };
  const count = (list: GithubList): number | undefined =>
    list === "issues" ? work.issues()?.length : list === "pulls" ? work.pulls()?.length : undefined;
  return (
    <Section title="GitHub" open={!ui.isFolded("github")} onToggle={() => ui.toggleFold("github")}>
      <For each={GITHUB_LISTS}>
        {(list) => (
          <Row href={href({ view: "github", list })} selected={current() === list}>
            <span class="flex-1">{GITHUB_LABEL[list]}</span>
            <Show when={count(list)}>
              {(shown) => <span class="text-small text-muted">{shown()}</span>}
            </Show>
          </Row>
        )}
      </For>
    </Section>
  );
}

/** What each list shows, below its heading. */
function ListView(props: { list: GithubList; work: WorkStore }) {
  return (
    <>
      <Show when={props.list === "pulls"}>
        <PullRequestsList work={props.work} />
      </Show>
      <Show when={props.list === "issues"}>
        <IssuesList work={props.work} />
      </Show>
      <Show when={props.list === "deployments"}>
        <Deployments />
      </Show>
    </>
  );
}

export { WorkDialog };

/** `/github/:list`: issues, pull requests or deployments, with an optional preview. */
export function GitHubPage() {
  const { api } = useContext(AppDataContext);
  const { desk } = useContext(FormFactorContext);
  const address = useAddress();
  const navigate = useNavigate();
  const work = workStoreOf(api);
  followWork(work, "page");
  const here = () => {
    const now = address();
    return now.view === "github" ? now : undefined;
  };
  const list = (): GithubList => here()?.list ?? "pulls";
  // Only an issue or a pull request has a preview.
  const preview = () => (list() === "deployments" ? undefined : here()?.preview);
  // The preview at full size, over the page: `?full=1` keeps it across a reload.
  const full = () => (here()?.full === true ? preview() : undefined);
  const label = (one: GithubList): string => {
    const count =
      one === "issues" ? work.issues()?.length : one === "pulls" ? work.pulls()?.length : undefined;
    return count === undefined ? GITHUB_LABEL[one] : `${GITHUB_LABEL[one]} · ${count}`;
  };
  return (
    <Show
      when={desk()}
      fallback={
        <Show
          when={preview()}
          fallback={
            <div class="py-2">
              <div class="px-3">
                <Problems work={work} />
              </div>
              <Show when={list() !== "deployments"} fallback={<Deployments />}>
                <PullRequestsList work={work} />
                <IssuesList work={work} />
              </Show>
            </div>
          }
        >
          {(param) => (
            <Preview
              list={list() === "issues" ? "issues" : "pulls"}
              param={param()}
              work={work}
              phone
            />
          )}
        </Show>
      }
    >
      <div class="relative flex min-h-0 flex-1">
        <div class="min-w-0 flex-1 overflow-y-auto p-6">
          <div class="mb-4 flex items-center gap-3">
            <h1 class="m-0 text-heading font-semibold">GitHub</h1>
            <span class="flex-1" />
            <For each={GITHUB_LISTS}>
              {(one) => (
                <Button selected={list() === one} href={href({ view: "github", list: one })}>
                  {label(one)}
                </Button>
              )}
            </For>
          </div>
          <Show when={list() !== "deployments"}>
            <Problems work={work} list={list() === "issues" ? "issues" : "pulls"} />
          </Show>
          <ListView list={list()} work={work} />
          <Show when={list() === "pulls"}>
            <p class="mt-3 mb-0 text-muted">
              State colours are GitHub's: open green, draft grey, merged purple, closed red.
            </p>
          </Show>
        </div>
        <Show when={preview()}>
          {(param) => (
            // Over the tables, not beside them: opening a preview never moves the list.
            <div class="absolute top-0 right-0 bottom-0 z-10 flex max-w-full shadow-raised">
              <PanelSplitter side="preview" />
              <Preview
                list={list() === "issues" ? "issues" : "pulls"}
                param={param()}
                work={work}
                phone={false}
              />
            </div>
          )}
        </Show>
      </div>
      <Show when={full()}>
        {(param) => (
          <WorkDialog
            list={list() === "issues" ? "issues" : "pulls"}
            param={param()}
            pageLink={false}
            onClose={() =>
              navigate(href({ view: "github", list: list(), preview: param() }), { replace: true })
            }
          />
        )}
      </Show>
    </Show>
  );
}
