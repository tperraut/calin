// What the preview of an issue or a pull request reads and knows: shared by the drawer
// (`Preview`) and the full-size dialog (`WorkDialog`), which draw the same header and body.
import type { IssueDetail } from "@calin/client/gen/IssueDetail";
import type { IssueState } from "@calin/client/gen/IssueState";
import type { PullRequestDetail } from "@calin/client/gen/PullRequestDetail";
import type { PullRequestDiff } from "@calin/client/gen/PullRequestDiff";
import type { PullRequestState } from "@calin/client/gen/PullRequestState";
import type { WorkComment } from "@calin/client/gen/WorkComment";
import type { WorkPullRequest } from "@calin/client/gen/WorkPullRequest";
import { createEffect, createMemo, createSignal, onSettled, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { checksSignature, failedRunsOf, parsePreview, safeUrl } from "./model";
import type { WorkStore } from "./work";

/** How often the open pull request is read again while a re-run is awaited. */
export const RERUN_POLL_MS = 5_000;
/** How often it is read again while Copilot reviews it. */
export const COPILOT_POLL_MS = 30_000;

/** What the header shows: known from a row of the lists before the detail is read. */
export type Header = {
  title: string;
  number: number;
  state: PullRequestState | IssueState;
  repo: string;
  /** Where the item is on github.com, when GitHub gave a web address. */
  url: string | undefined;
  /** A pull request's branches, when GitHub gave one of them. */
  branches: Branches | undefined;
};

/** Where a pull request goes and comes from; a `head` of `null` is in a fork. */
export type Branches = { base: string; head: string | null } | { base: null; head: string };

const branchesOf = ({ base, branch }: WorkPullRequest): Branches | undefined => {
  if (base !== null) return { base, head: branch };
  return branch === null ? undefined : { base, head: branch };
};

/** What the body shows once the detail is read, whichever kind is open. */
export type Body = {
  who: string;
  body: string;
  comments: readonly WorkComment[];
};

/** The two pages of a pull request's preview: what was said, and what the files look like. */
export type PreviewTab = "conversation" | "files";

/** What a read of the diff is asked for. */
type DiffAsked = {
  key: string;
  repo: string | undefined;
  named: { repoKey: string; number: number } | undefined;
};

/** What a read of the preview was started for: kept to tell a new item from a better known repo. */
type Started = {
  asked: {
    list: "issues" | "pulls";
    named: { repoKey: string; number: number } | undefined;
    repo: string | undefined;
    key: string;
  };
  fresh: boolean;
  pull: PullRequestDetail | undefined;
  issue: IssueDetail | undefined;
};

export type PreviewModel = ReturnType<typeof createPreviewModel>;

export function createPreviewModel(props: {
  list: "issues" | "pulls";
  param: string;
  work: WorkStore;
}) {
  const { api, sessions } = useContext(AppDataContext);
  const ref = createMemo(() => parsePreview(props.param));
  const rows = () => (props.list === "pulls" ? props.work.pulls() : props.work.issues());
  // The catalog id of the repo `?preview=` names, once the lists are read. The server takes
  // `owner/repo` as well, so the detail is read without waiting for them.
  const repoId = createMemo(() => {
    const named = ref();
    const items = rows();
    if (named === undefined) return undefined;
    if (items === undefined) return named.repoKey;
    const found = items.find((item) => props.work.repoKey(item) === named.repoKey);
    return found?.repo_id ?? named.repoKey;
  });
  const address = () => {
    const named = ref();
    return named === undefined ? "" : `${named.repoKey}#${named.number}`;
  };
  const [pull, setPull] = createSignal<PullRequestDetail | undefined>();
  const [issue, setIssue] = createSignal<IssueDetail | undefined>();
  const [loadError, setLoadError] = createSignal<string | undefined>();
  let generation = 0;
  // The repo id the last read failed with: a better known one is worth a new read.
  let failedRepo: string | undefined;

  /**
   * Whether the checks are no longer what they were when Re-run CI was asked (`wait`): the checks
   * differ, or the runs that failed are not failing any more (a run starts again before its
   * checks are listed again).
   */
  const checksChanged = async (wait: string, detail: PullRequestDetail): Promise<boolean> => {
    if (wait !== checksSignature(detail.checks)) return true;
    try {
      const one = detail.pull_request;
      const runs = await api.listWorkRuns({ repo: one.repo_id });
      return failedRunsOf(runs.items, one).length === 0;
    } catch {
      return false;
    }
  };

  /** What is asked for now: read in a tracking scope, or by whoever reads again. */
  const ask = () => ({ list: props.list, named: ref(), repo: repoId(), key: address() });

  /** Reads what is open now; resolves to the pull request when it is one and the read went through. */
  const load = async (asked = ask()): Promise<PullRequestDetail | undefined> => {
    const { list, named, repo, key } = asked;
    if (named === undefined || repo === undefined) return undefined;
    const mine = ++generation;
    failedRepo = undefined;
    let read: PullRequestDetail | undefined;
    try {
      if (list === "pulls") {
        const changed = sessions.trackWorkChanges();
        const detail = await props.work.readPull(repo, named.number);
        if (mine !== generation) return undefined;
        const own = detail.pull_request.repo_id;
        if (repo !== own && changed(own) && detail.pull_request.state !== "merged")
          return load({ ...asked, repo: own });
        props.work.keepPull(key, detail);
        setPull(detail);
        read = detail;
        // The checks changed since Re-run CI was asked: the wait is over.
        const wait = props.work.rerunAskedAt(own, named.number);
        if (wait !== undefined && (await checksChanged(wait, detail))) {
          props.work.setRerunAsked(own, named.number, undefined);
          void props.work.refresh();
        }
      } else {
        const detail = await api.getIssue(repo, named.number);
        if (mine !== generation) return undefined;
        props.work.keepIssue(key, detail);
        setIssue(detail);
      }
      setLoadError(undefined);
    } catch (problem) {
      if (mine === generation) {
        failedRepo = repo;
        setLoadError(messageOf(problem));
      }
    }
    return read;
  };
  // A change of what is asked for reads again; so does the lists arriving after a read by
  // `owner/repo` that failed (the server could not match it), now with the catalog id. A read
  // that went through is not repeated when the lists name the same repo. What was read before
  // shows at once, and is read again behind it.
  createEffect(
    (prev: Started | undefined): Started | undefined => {
      const asked = ask();
      const same = prev?.asked.list === asked.list && prev.asked.named === asked.named;
      if (same && (failedRepo === undefined || failedRepo === asked.repo)) return prev;
      return {
        asked,
        fresh: !same,
        pull: asked.list === "pulls" ? props.work.lastPull(asked.key) : undefined,
        issue: asked.list === "issues" ? props.work.lastIssue(asked.key) : undefined,
      };
    },
    (now, before) => {
      // The compute ran again but found nothing new to read.
      if (now === undefined || now === before) return;
      if (now.fresh) {
        setPull(now.pull);
        setIssue(now.issue);
        setLoadError(undefined);
      }
      void load(now.asked);
    },
  );
  // The server read this repo's pull requests and found them changed: read the detail again.
  onSettled(() =>
    sessions.onWorkChanged((changed) => {
      if (props.list !== "pulls") return;
      if (changed === (pull()?.pull_request.repo_id ?? repoId())) void load();
    }),
  );
  // While a re-run or a Copilot review is awaited, read the pull request again until it ends.
  const awaited = createMemo(
    (): { key: string; every: number } | undefined => {
      const repo = pull()?.pull_request.repo_id ?? repoId();
      const number = ref()?.number;
      if (props.list !== "pulls" || repo === undefined || number === undefined) return undefined;
      const key = address();
      if (props.work.rerunAskedAt(repo, number) !== undefined) return { key, every: RERUN_POLL_MS };
      return props.work.copilotReviewing({ repo_id: repo, number })
        ? { key, every: COPILOT_POLL_MS }
        : undefined;
    },
    { equals: (a, b) => a?.key === b?.key && a?.every === b?.every },
  );
  createEffect(awaited, (now) => {
    if (now === undefined) return;
    const timer = setInterval(() => void load(), now.every);
    return () => clearInterval(timer);
  });

  // The "Files changed" tab of a pull request. Its diff is read when the tab is opened, not
  // before: a pull request can be large and most previews never look at it.
  // What is chosen, read and failed belongs to the item it was for (`key`): another item starts
  // on its Conversation, with the diff kept for it, if any.
  const [chosen, choose] = createSignal<{ key: string; tab: PreviewTab } | undefined>();
  const [read, setRead] = createSignal<{ key: string; diff: PullRequestDiff } | undefined>();
  const [failed, setFailed] = createSignal<{ key: string; text: string } | undefined>();
  const tab = (): PreviewTab => {
    const now = chosen();
    return now?.key === address() ? now.tab : "conversation";
  };
  const diff = (): PullRequestDiff | undefined => {
    const now = read();
    return now?.key === address() ? now.diff : props.work.lastDiff(address());
  };
  const diffError = (): string | undefined => {
    const now = failed();
    return now?.key === address() ? now.text : undefined;
  };
  let diffRead = 0;
  const loadDiff = async (asked: DiffAsked): Promise<void> => {
    const { key, repo, named } = asked;
    if (repo === undefined || named === undefined) return;
    const mine = ++diffRead;
    try {
      const got = await api.getPullRequestDiff(repo, named.number);
      props.work.keepDiff(key, got);
      if (mine !== diffRead) return;
      setRead({ key, diff: got });
      setFailed(undefined);
    } catch (problem) {
      if (mine === diffRead) setFailed({ key, text: messageOf(problem) });
    }
  };
  // Opening the tab reads the diff, whether or not one is kept: the kept one shows meanwhile.
  // The lists arriving and naming the repo by its catalog id is no reason to read again.
  const wantedDiff = createMemo(
    (): DiffAsked | undefined =>
      tab() === "files" && props.list === "pulls"
        ? { key: address(), repo: repoId(), named: ref() }
        : undefined,
    { equals: (a, b) => a?.key === b?.key },
  );
  createEffect(wantedDiff, (asked) => {
    if (asked !== undefined) void loadDiff(asked);
  });
  /** How many files the pull request changes, once known: GitHub's own count, else the diff's. */
  const filesCount = (): number | undefined => {
    const read = diff();
    return read !== undefined && !read.truncated ? read.files.length : pull()?.files.length;
  };

  const comment = async (text: string): Promise<void> => {
    const [repo, named] = [repoId(), ref()];
    if (repo === undefined || named === undefined) return;
    const kind = props.list === "pulls" ? "pull_request" : "issue";
    await api.commentWork(repo, kind, named.number, text);
    await load();
  };

  /** The header: from the detail when it is read, else from the row the lists show for it. */
  const header = (): Header | undefined => {
    const detail = pull();
    if (detail !== undefined) {
      const one = detail.pull_request;
      return {
        title: one.title,
        number: one.number,
        state: one.state,
        repo: props.work.repoName(one),
        url: safeUrl(one.url),
        branches: branchesOf(one),
      };
    }
    const found = issue();
    if (found !== undefined) {
      return {
        title: found.issue.title,
        number: found.issue.number,
        state: found.issue.state,
        repo: props.work.repoName({ repo_id: repoId() ?? "" }),
        url: safeUrl(found.issue.url),
        branches: undefined,
      };
    }
    const named = ref();
    const items = rows();
    if (named === undefined || items === undefined) return undefined;
    for (const item of items) {
      const one = "issue" in item ? item.issue : item;
      if (one.number !== named.number || props.work.repoKey(item) !== named.repoKey) continue;
      return {
        title: one.title,
        number: one.number,
        state: one.state,
        repo: props.work.repoName(item),
        url: safeUrl(one.url),
        branches: "issue" in item ? undefined : branchesOf(item),
      };
    }
    return undefined;
  };

  /** The body: only once the detail is read. */
  const body = (): Body | undefined => {
    const detail = pull();
    if (detail !== undefined) {
      return {
        who: `Pull request · opened by ${detail.pull_request.author ?? "someone"}`,
        body: detail.body,
        comments: detail.comments,
      };
    }
    const found = issue();
    if (found === undefined) return undefined;
    return {
      who: `Issue · opened by ${found.issue.author ?? "someone"}`,
      body: found.body,
      comments: found.comments,
    };
  };

  return {
    ref,
    repoId,
    pull,
    issue,
    loadError,
    load,
    comment,
    header,
    body,
    isPull: () => props.list === "pulls",
    tab,
    setTab: (next: PreviewTab) => choose({ key: address(), tab: next }),
    diff,
    diffError,
    filesCount,
  };
}
