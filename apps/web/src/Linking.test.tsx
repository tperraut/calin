import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import { App } from "./App";
import type { Api } from "@calin/client/api/http";
import type { Health } from "@calin/client/gen/Health";
import type { IssueDetail } from "@calin/client/gen/IssueDetail";
import type { WorkLink } from "@calin/client/gen/WorkLink";
import { canUnlink, originWords } from "@calin/client/links";
import { createAppState } from "./state/app";
import { fakeApi, FakeSocket, immediately, makeRepo, makeSession } from "./test/fakes";
import {
  click,
  control,
  find,
  findByText,
  mount,
  pageShown,
  unmountAll,
  until,
} from "./test/render";

// Linking by hand (GitHub work spec, section 1), from an issue's page.

afterEach(() => unmountAll());

const health: Health = {
  name: "calin",
  version: "0.1.0",
  dry_run: true,
  runners: ["mock"],
  github_problem: null,
};

const issue: IssueDetail = {
  issue: {
    repo_id: "api",
    number: 4,
    title: "Health check",
    url: "https://github.com/acme/api/issues/4",
    state: "open",
    author: "octocat",
    labels: [],
    updated_at: 1,
  },
  body: "",
  comments: [],
} as unknown as IssueDetail;

const link = (sessionId: string, origin: WorkLink["origin"]): WorkLink => ({
  session_id: sessionId,
  repo_id: "api",
  kind: "issue",
  number: 4,
  url: "https://github.com/acme/api/issues/4",
  title: "Health check",
  origin,
  branch: null,
  linked_at: 1,
});

const sessions = [
  makeSession("s1", 1000, { title: "Started from it", status: "review" }),
  makeSession("s2", 2000, { title: "Linked by hand", status: "review" }),
  makeSession("s3", 3000, { title: "Free one", status: "running" }),
  makeSession("s4", 4000, { title: "Over", status: "done" }),
];

async function open(routes: Partial<Api>) {
  history.replaceState(null, "", "/work/api/issue/4");
  const socket = new FakeSocket();
  // The issue answers before the sessions list arrives, as on a fresh load: the page names
  // the linked sessions once it is there.
  const api = fakeApi({
    health: () => Promise.resolve(health),
    listRepos: () => Promise.resolve([makeRepo("api")]),
    getIssue: () => Promise.resolve(issue),
    ...routes,
  });
  const state = createAppState({ api, socket, schedule: immediately });
  const host = mount(() => <App state={state} />);
  socket.setState("open");
  await until(() => pageShown(host));
  await until(() => host.querySelector('[data-part="item-sessions"]') !== null);
  for (const session of sessions) socket.emit("sessions", { op: "session_upserted", session });
  socket.emit("sessions", { op: "subscribed", topic: "sessions", head_seq: 0 });
  return { host, sessions: () => find(host, '[data-part="item-sessions"]') };
}

describe("linking by hand", () => {
  it("says how each link came to be, and which can be undone", () => {
    expect(originWords.user).toBe("linked by hand");
    expect(["user", "branch"].every((origin) => canUnlink(origin as WorkLink["origin"]))).toBe(
      true,
    );
    expect(canUnlink("started_from") || canUnlink("opened") || canUnlink("impact")).toBe(false);
  });

  it("lists an issue's sessions, unlinks one linked by hand and links another", async () => {
    let links = [link("s1", "started_from"), link("s2", "user")];
    const listLinks = vi.fn<Api["listLinks"]>(() => Promise.resolve(links));
    const unlinkWork = vi.fn<Api["unlinkWork"]>((id) => {
      links = links.filter((one) => one.session_id !== id);
      return Promise.resolve();
    });
    const linkWork = vi.fn<Api["linkWork"]>((id) => {
      const made = link(id, "user");
      links = [...links, made];
      return Promise.resolve(made);
    });
    const { host, sessions } = await open({ listLinks, unlinkWork, linkWork });
    await until(() => host.querySelector('[data-part="item-sessions"] li') !== null);
    expect(sessions().textContent).toContain("Started from it");
    expect(sessions().textContent).toContain("started from it");
    // Only the one linked by hand can be unlinked.
    expect(sessions().querySelectorAll("li button")).toHaveLength(1);
    await click(findByText(sessions(), "button", "Unlink"));
    await until(() => unlinkWork.mock.calls.length === 1);
    expect(unlinkWork).toHaveBeenCalledWith("s2", { repo_id: "api", kind: "issue", number: 4 });
    await until(() => !sessions().textContent?.includes("Linked by hand"));

    await click(findByText(sessions(), "button", "Link to a session…"));
    const form = find<HTMLFormElement>(host, 'form[aria-label="Link to a session"]');
    const select = control<HTMLSelectElement>(form, "Session");
    // Sessions not over and not linked yet, newest first.
    expect([...select.options].map((option) => option.textContent)).toEqual([
      "Free one",
      "Linked by hand",
    ]);
    await click(findByText(form, "button", "Link"));
    await until(() => linkWork.mock.calls.length === 1);
    expect(linkWork).toHaveBeenCalledWith("s3", { repo_id: "api", kind: "issue", number: 4 });
    await until(() => sessions().textContent?.includes("Free one") === true);
  });
});
