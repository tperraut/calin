import { sessionTopic, TOPIC_SESSIONS } from "@calin/client/api/socket";
import type { Artifact } from "@calin/client/gen/Artifact";
import {
  deferred,
  makeDetail,
  makeEvent,
  makeSession,
  makeSessionRepo,
  signedOut,
} from "@calin/client/testing/fixtures";
import { makeAgent, makeTeamMember } from "@calin/client/testing/orchestration";
import { describe, expect, it, vi } from "vite-plus/test";
import { DESK, mountApp, PHONE, until } from "../../test/app";
import { find, settle, unmountAll } from "../../test/render";

const artifact = (over: Partial<Artifact>): Artifact => ({
  session_id: "t1",
  session_title: "Export invoices",
  session_repo_id: "r1",
  repo: "api",
  path: "docs/plan.md",
  kind: "markdown",
  size: 10,
  modified: 1,
  for_user: true,
  ...over,
});

const found = [
  artifact({ path: ".archify/architecture-x-1/x.html", kind: "html" }),
  artifact({ path: "docs/flow.svg", kind: "svg", session_id: "c1", session_title: "coder api" }),
  artifact({ path: "docs/plan.md" }),
];

const sessions = () => [
  makeSession("t1", 1000, { title: "Export invoices", status: "running" }),
  makeSession("c1", 2000, {
    title: "coder api",
    status: "running",
    parent_session_id: "t1",
    root_session_id: "t1",
  }),
];

const buttons = (host: HTMLElement, name: string) =>
  [...host.querySelectorAll<HTMLButtonElement>("button")].filter(
    (button) => (button.getAttribute("aria-label") ?? button.textContent) === name,
  );

describe("an HTML artifact in its own tab", () => {
  const link = 'a[aria-label="Open in new tab"]';
  const child = artifact({
    kind: "html",
    session_id: "c1",
    session_title: "coder api",
    path: "docs/a + #?&%|.htm",
  });
  const address = "/tasks/t1/artifacts/view?open=c1%7Cr1%7Cdocs%2Fa+%2B+%23%3F%26%25%7C.htm";

  it("offers the same icon link on the HTML card and in its full-size dialog only", async () => {
    const { host } = await mountApp("/tasks/t1/artifacts", {
      sessions: sessions(),
      api: { listArtifacts: () => Promise.resolve([child, ...found.slice(1)]) },
    });
    await until(() => buttons(host, "Open full size").length === 3);
    expect(host.querySelectorAll(`main ${link}`)).toHaveLength(1);
    const checkIcon = (root: Element) => {
      const icon = find<HTMLAnchorElement>(root, link);
      expect(icon.querySelector("svg")).not.toBeNull();
      expect(icon.textContent).toBe("");
      expect(icon.getAttribute("href")).toBe(address);
      expect(icon.target).toBe("_blank");
      expect(icon.rel).toBe("noopener noreferrer");
    };
    checkIcon(find(host, "main li"));
    buttons(host, "Open full size")[0].click();
    await settle();
    checkIcon(find(document.body, '[role="dialog"]'));
    buttons(document.body, "Close")[0].click();
    await settle();
    buttons(host, "Open full size")[1].click();
    await settle();
    expect(find(document.body, '[role="dialog"]').querySelector(link)).toBeNull();
  });

  it("loads the selected child page by session, repo and path without the task layout", async () => {
    const listArtifacts = vi.fn(() =>
      Promise.resolve([
        { ...child, session_id: "t1" },
        { ...child, session_repo_id: "r2" },
        { ...child, path: "other.htm" },
        child,
      ]),
    );
    const { host } = await mountApp(address, { api: { listArtifacts }, width: PHONE });
    await until(() => host.querySelector("iframe") !== null);
    expect(listArtifacts).toHaveBeenCalledWith("t1");
    expect(find(host, "header").textContent).toContain("Calin");
    expect(find(host, "header").textContent).toContain("a + #?&%|.htm");
    expect(host.querySelector("nav")).toBeNull();
    expect(host.querySelectorAll("iframe")).toHaveLength(1);
    const frame = find(host, "iframe");
    expect(frame.getAttribute("src")).toBe(
      "/api/v1/sessions/c1/artifacts/file?repo=r1&path=docs%2Fa%20%2B%20%23%3F%26%25%7C.htm",
    );
    expect(frame.getAttribute("sandbox")).toBe("allow-scripts");
    expect(frame.getAttribute("referrerpolicy")).toBe("no-referrer");
  });

  it.each(["t1%7Cr1%7Cdocs%2Fplan.md", "t1%7C%7Cgone.html"])(
    "refuses non-HTML or missing entries (%s)",
    async (key) => {
      const { host } = await mountApp(`/tasks/t1/artifacts/view?open=${key}`, {
        api: { listArtifacts: () => Promise.resolve(found) },
      });
      await until(() => host.textContent?.includes("This page is unavailable.") === true);
      expect(host.querySelector("iframe")).toBeNull();
    },
  );

  it("waits for sign-in before requesting the artifact list", async () => {
    const listArtifacts = vi.fn(() => Promise.resolve([child]));
    const { host } = await mountApp(address, {
      api: { me: () => Promise.reject(signedOut()), listArtifacts },
    });
    await until(() => host.textContent?.includes("Sign in") === true);
    expect(listArtifacts).not.toHaveBeenCalled();
    expect(host.querySelector("iframe")).toBeNull();
  });

  it("shows a failed list request without opening a frame", async () => {
    const { host } = await mountApp(address, {
      api: { listArtifacts: () => Promise.reject(new Error("Cannot read this task")) },
    });
    await until(() => host.textContent?.includes("Cannot read this task") === true);
    expect(host.querySelector("iframe")).toBeNull();
  });
});

describe("the Artifacts tool", () => {
  const search = async (host: HTMLElement, value: string) => {
    const input = find<HTMLInputElement>(host, 'main input[aria-label="Search artifacts"]');
    input.value = value;
    input.dispatchEvent(new Event("input", { bubbles: true }));
    await settle();
  };

  const sortBy = async (host: HTMLElement, value: string) => {
    const select = find<HTMLSelectElement>(host, 'main select[aria-label="Sort by"]');
    select.value = value;
    select.dispatchEvent(new Event("change", { bubbles: true }));
    await settle();
  };

  const names = (host: HTMLElement) =>
    [...host.querySelectorAll("main li[aria-label]")].map((card) =>
      card.getAttribute("aria-label"),
    );

  it("searches only card metadata as you type without reloading the list", async () => {
    const listArtifacts = vi.fn(() => Promise.resolve(found));
    const { host } = await mountApp("/tasks/t1/artifacts", {
      sessions: sessions(),
      api: { listArtifacts, readArtifactText: () => Promise.resolve("Secret content") },
    });
    await until(() => buttons(host, "Open full size").length === 3);
    const reads = listArtifacts.mock.calls.length;
    await search(host, "  FlOw.Sv  ");
    expect(names(host)).toEqual(["flow.svg"]);
    await search(host, "API/DoCs");
    expect(names(host)).toEqual(["flow.svg", "plan.md"]);
    await search(host, "docuMent");
    expect(names(host)).toEqual(["plan.md"]);
    await search(host, "CODER");
    expect(names(host)).toEqual(["flow.svg"]);
    await search(host, "secret content");
    expect(names(host)).toEqual([]);
    expect(find(host, "main").textContent).toContain("No matching artifacts.");
    expect(find(host, 'section[aria-label="Artifacts"]').textContent).toContain("x.html");
    await search(host, "  ");
    expect(names(host)).toEqual(["x.html", "flow.svg", "plan.md"]);
    expect(listArtifacts).toHaveBeenCalledTimes(reads);
  });

  it("keeps the query and order through refresh and restores newest on demand", async () => {
    let files = found;
    const { host } = await mountApp("/tasks/t1/artifacts", {
      sessions: sessions(),
      width: PHONE,
      api: { listArtifacts: () => Promise.resolve(files) },
    });
    await until(() => buttons(host, "Open full size").length === 3);
    await sortBy(host, "name");
    expect(names(host)).toEqual(["flow.svg", "plan.md", "x.html"]);
    await search(host, "export");
    expect(names(host)).toEqual(["plan.md", "x.html"]);
    files = [artifact({ path: "z/A.md" }), ...found];
    buttons(host, "Refresh")[0]!.click();
    await until(() => names(host).length === 3);
    expect(names(host)).toEqual(["A.md", "plan.md", "x.html"]);
    await search(host, "");
    expect(names(host)).toEqual(["A.md", "flow.svg", "plan.md", "x.html"]);
    await sortBy(host, "newest");
    expect(names(host)).toEqual(["A.md", "x.html", "flow.svg", "plan.md"]);
  });

  it("finds the planner recap outside the recent conversation for Value", async () => {
    const events = [
      makeEvent(1, { type: "agent_spawned", agent: makeAgent("a1", { session_id: "t1" }) }),
      makeEvent(
        2,
        {
          type: "item_completed",
          item: { id: "m", status: "completed", content: { kind: "text", text: "Read plan.md" } },
        },
        "a1",
      ),
      ...Array.from({ length: 60 }, (_, i) =>
        makeEvent(i + 3, { type: "user_message", text: "More" }),
      ),
      makeEvent(63, { type: "session_status", status: "review", reason: null }),
    ].map((event) => ({ ...event, session_id: "t1" }));
    const getConversation = vi.fn(async (_id: string, full = false) => ({
      head_seq: events.length,
      events: full ? events : events.filter((event) => event.seq !== 2),
      recent_from: full ? 1 : 3,
      has_older: !full,
      prompts: 60,
      questions: 0,
    }));
    const { host } = await mountApp("/tasks/t1/artifacts", {
      width: PHONE,
      sessions: [makeSession("t1", 1000, { head_seq: events.length })],
      api: { listArtifacts: async () => found, getConversation },
    });
    await until(() => names(host).length === 3);
    expect(getConversation).not.toHaveBeenCalled();
    await sortBy(host, "value");
    await until(() => names(host)[0] === "plan.md");
    expect(getConversation).toHaveBeenLastCalledWith("t1", true);
  });

  it.each([DESK, PHONE])("puts the planner's files first only for Value at %i", async (width) => {
    const { host, socket } = await mountApp("/tasks/t1/artifacts", {
      width,
      sessions: sessions(),
      api: {
        listArtifacts: () => Promise.resolve(found),
        getTeam: async () => [makeTeamMember("t1", { agent_id: "a1" })],
      },
    });
    await until(() => names(host).length === 3);
    const topic = sessionTopic("t1");
    const reply = (seq: number, agent: string, text: string) => {
      socket.emit(topic, {
        op: "event",
        topic,
        event: makeEvent(
          seq,
          {
            type: "item_completed",
            item: { id: String(seq), status: "completed", content: { kind: "text", text } },
          },
          agent,
        ),
      });
    };
    const before = width === DESK ? 1 : 0;
    expect(socket.subscriberCount(topic)).toBe(before);
    await sortBy(host, "value");
    expect(socket.subscriberCount(topic)).toBe(1);
    expect(socket.subscriberCount(sessionTopic("c1"))).toBe(0);
    expect(names(host)).toEqual(["x.html", "flow.svg", "plan.md"]);
    socket.emit(topic, {
      op: "event",
      topic,
      event: makeEvent(1, { type: "agent_spawned", agent: makeAgent("a1", { session_id: "t1" }) }),
    });
    socket.emit(topic, {
      op: "event",
      topic,
      event: makeEvent(2, { type: "session_status", status: "running", reason: null }),
    });
    reply(3, "a1", "Working on plan.md");
    socket.emit(topic, { op: "subscribed", topic, head_seq: 3 });
    await settle();
    expect(names(host)).toEqual(["x.html", "flow.svg", "plan.md"]);
    reply(4, "a1", "Read [the plan](api/docs/plan.md) and flow.svg.");
    reply(5, "a1", "  \n ");
    reply(6, "helper", "x.html");
    socket.emit(topic, {
      op: "event",
      topic,
      event: makeEvent(7, { type: "session_status", status: "review", reason: null }),
    });
    await settle();
    expect(names(host)).toEqual(["flow.svg", "plan.md", "x.html"]);
    await search(host, "invoices");
    expect(names(host)).toEqual(["plan.md", "x.html"]);
    await sortBy(host, "newest");
    expect(names(host)).toEqual(["x.html", "plan.md"]);
    expect(socket.subscriberCount(topic)).toBe(before);
  });

  it("lists what the task and its child sessions produced, with who made each", async () => {
    const listArtifacts = vi.fn(() => Promise.resolve(found));
    const { host } = await mountApp("/tasks/t1/artifacts", {
      sessions: sessions(),
      api: { listArtifacts },
    });
    await until(() => find(host, "main").textContent?.includes("x.html") === true);
    expect(listArtifacts).toHaveBeenCalledWith("t1");
    const text = find(host, "main").textContent ?? "";
    expect(text).toContain("Page · api/.archify/architecture-x-1/x.html · by Export invoices");
    expect(text).toContain("Diagram · api/docs/flow.svg · by coder api");
    expect(text).toContain("Document · api/docs/plan.md");
    // A diagram is shown as a picture, from a route that sandboxes it.
    const picture = find<HTMLImageElement>(host, "main img");
    expect(picture.getAttribute("src")).toBe(
      "/api/v1/sessions/c1/artifacts/file?repo=r1&path=docs%2Fflow.svg",
    );
  });

  it("previews a document by its first lines and a page in a sandboxed frame", async () => {
    const readArtifactText = vi.fn(() =>
      Promise.resolve("# Plan\n\nFirst the API.\n\n<img src=x onerror=alert(1)>"),
    );
    const { host } = await mountApp("/tasks/t1/artifacts", {
      sessions: sessions(),
      api: { listArtifacts: () => Promise.resolve(found), readArtifactText },
    });
    await until(() => find(host, "main").textContent?.includes("First the API.") === true);
    expect(readArtifactText).toHaveBeenCalledWith("t1", "r1", "docs/plan.md");
    const previews = [...host.querySelectorAll<HTMLElement>('main [data-part="preview"]')];
    expect(previews).toHaveLength(3);
    // The agent's Markdown never becomes HTML, in the preview as at full size.
    expect(previews[2].querySelector("p.font-semibold")?.textContent).toBe("Plan");
    expect(previews[2].querySelector("img")).toBeNull();
    const frame = find<HTMLIFrameElement>(previews[0], "iframe");
    // As at full size: scripts may draw the page, in an opaque origin that cannot reach the app.
    expect(frame.getAttribute("sandbox")).toBe("allow-scripts");
    expect(frame.getAttribute("src")).toContain("x.html");
    // A click on a preview opens the artifact at full size.
    previews[2].click();
    await until(() => document.body.querySelector('[role="dialog"]') !== null);
  });

  it("links each artifact to the conversation of the agent that made it", async () => {
    const getTeam = () =>
      Promise.resolve([
        makeTeamMember("t1", { agent_id: "a1", name: "Export invoices" }),
        makeTeamMember("c1", { agent_id: "a2", name: "coder api" }),
      ]);
    const { host } = await mountApp("/tasks/t1/artifacts", {
      sessions: sessions(),
      api: { listArtifacts: () => Promise.resolve(found), getTeam },
    });
    await until(() => host.querySelector('main a[href*="agent=a2"]') !== null);
    const link = find<HTMLAnchorElement>(host, 'main a[href*="agent=a2"]');
    // An arrow at the card's bottom right; the agent's name is its tooltip.
    expect(link.querySelector("svg")).not.toBeNull();
    expect(link.getAttribute("aria-label")).toBe("Open the conversation of coder api");
    expect(link.getAttribute("href")).toBe("/tasks/t1?agent=a2");
  });

  describe("editor links", () => {
    const repoOf = (id: string) =>
      makeSessionRepo("r1", { session_id: id, name: "api", path: `/code/api/.worktrees/${id}` });
    const open = async () => {
      const getSession = vi.fn((id: string) =>
        Promise.resolve(makeDetail(makeSession(id), [repoOf(id)])),
      );
      const { host } = await mountApp("/tasks/t1/artifacts", {
        sessions: sessions(),
        api: { listArtifacts: () => Promise.resolve(found), getSession },
      });
      await until(() => find(host, "main").textContent?.includes("x.html") === true);
      await settle();
      return { host, getSession };
    };

    it("links each path to its own session's worktree, reading each session once", async () => {
      const { host, getSession } = await open();
      const hrefs = (scheme: string) =>
        [...host.querySelectorAll<HTMLAnchorElement>(`main a[href^="${scheme}"]`)].map((a) =>
          a.getAttribute("href"),
        );
      expect(hrefs("vscode://")).toEqual([
        "vscode://file/code/api/.worktrees/t1/.archify/architecture-x-1/x.html",
        "vscode://file/code/api/.worktrees/c1/docs/flow.svg",
        "vscode://file/code/api/.worktrees/t1/docs/plan.md",
      ]);
      expect(hrefs("zed://")[1]).toBe("zed://file/code/api/.worktrees/c1/docs/flow.svg");
      // Three artifacts, two sessions: only the child session's detail is the tool's alone.
      expect(getSession.mock.calls.filter(([id]) => id === "c1")).toHaveLength(1);
    });

    it("keeps a path as text on a browser that is not on the server's computer", async () => {
      const dom = (window as unknown as { happyDOM: { setURL(url: string): void } }).happyDOM;
      const here = window.location.href;
      dom.setURL("http://calin.tail1234.ts.net/tasks/t1/artifacts");
      try {
        const { host } = await open();
        expect(
          host.querySelectorAll('main a[href^="vscode://"], main a[href^="zed://"]'),
        ).toHaveLength(0);
        expect(find(host, "main").textContent).toContain(
          "Page · api/.archify/architecture-x-1/x.html",
        );
        unmountAll();
      } finally {
        dom.setURL(here);
      }
    });
  });

  it("opens a page in a sandboxed frame with no access to the app's origin", async () => {
    const { host } = await mountApp("/tasks/t1/artifacts", {
      sessions: sessions(),
      api: { listArtifacts: () => Promise.resolve(found) },
    });
    await until(() => buttons(host, "Open full size").length === 3);
    buttons(host, "Open full size")[0]!.click();
    await settle();
    const frame = find<HTMLIFrameElement>(document.body, '[role="dialog"] iframe');
    expect(frame.getAttribute("src")).toBe(
      "/api/v1/sessions/t1/artifacts/file?repo=r1&path=.archify%2Farchitecture-x-1%2Fx.html",
    );
    // Scripts may run; the same origin is never granted, so no cookie and no `/api` call.
    expect(frame.getAttribute("sandbox")).toBe("allow-scripts");
    expect(frame.getAttribute("referrerpolicy")).toBe("no-referrer");
    buttons(document.body, "Close")[0]!.click();
    await settle();
    expect(document.body.querySelector('[role="dialog"]')).toBeNull();
  });

  it("opens again the artifact that was open when the user left the task", async () => {
    const mount = () =>
      mountApp("/tasks/t1/artifacts", {
        sessions: sessions(),
        api: { listArtifacts: () => Promise.resolve(found) },
      });
    const first = await mount();
    await until(() => buttons(first.host, "Open full size").length === 3);
    await search(first.host, "diagram");
    buttons(first.host, "Open full size")[0]!.click();
    await settle();
    unmountAll();

    await mount();
    await until(() => document.body.querySelector('[role="dialog"] img') !== null);
    expect(find<HTMLImageElement>(document.body, '[role="dialog"] img').src).toContain("flow.svg");

    // Closed, it stays closed the next time.
    buttons(document.body, "Close")[0]!.click();
    await settle();
    unmountAll();
    const again = await mount();
    await until(() => buttons(again.host, "Open full size").length === 3);
    expect(document.body.querySelector('[role="dialog"]')).toBeNull();
  });

  it("reads a Markdown artifact as Markdown, never as HTML", async () => {
    const readArtifactText = vi.fn(() => Promise.resolve("# Plan\n\n<img src=x onerror=alert(1)>"));
    const { host } = await mountApp("/tasks/t1/artifacts", {
      sessions: sessions(),
      api: { listArtifacts: () => Promise.resolve(found), readArtifactText },
    });
    await until(() => buttons(host, "Open full size").length === 3);
    buttons(host, "Open full size")[2]!.click();
    await until(() => readArtifactText.mock.calls.length > 0);
    expect(readArtifactText).toHaveBeenCalledWith("t1", "r1", "docs/plan.md");
    const dialog = find(document.body, '[role="dialog"]');
    await until(() => dialog.textContent?.includes("onerror") === true);
    expect(dialog.querySelector("img")).toBeNull();
  });

  it("keeps loading, errors and an empty task distinct from an empty search", async () => {
    const pending = deferred<Artifact[]>();
    let response = pending.promise;
    const { host } = await mountApp("/tasks/t1/artifacts", {
      sessions: sessions(),
      api: { listArtifacts: () => response },
    });
    await until(() => buttons(host, "Refresh").length > 0);
    await search(host, "missing");
    const main = find(host, "main");
    expect(main.textContent).toContain("Loading…");
    pending.reject(new Error("Cannot list artifacts"));
    await until(() => main.textContent?.includes("Cannot list artifacts") === true);
    response = Promise.resolve([]);
    buttons(host, "Refresh")[0]!.click();
    await until(() => find(host, "main").textContent?.includes("Nothing produced yet") === true);
    expect(main.textContent).not.toContain("No matching artifacts.");
  });
});

describe("the other files of a task", () => {
  const other = [
    artifact({ path: "scratch/draft.md", for_user: false }),
    artifact({ path: "scratch/try.html", kind: "html", for_user: false }),
    artifact({ path: "scratch/shot.png", kind: "image", for_user: false }),
  ];
  const mount = async (list: Artifact[], width = DESK) => {
    const readArtifactText = vi.fn(() => Promise.resolve("Text"));
    const { host } = await mountApp("/tasks/t1/artifacts", {
      sessions: sessions(),
      width,
      api: { listArtifacts: () => Promise.resolve(list), readArtifactText },
    });
    await until(() => host.querySelector('main section[aria-label="Other files"]') !== null);
    const main = find(host, "main");
    const section = find(main, 'section[aria-label="Other files"]');
    const toggle = find<HTMLButtonElement>(section, "button[aria-expanded]");
    const names = (within: Element) =>
      [...within.querySelectorAll("li[aria-label]")].map((card) => card.getAttribute("aria-label"));
    const search = async (value: string) => {
      const input = find<HTMLInputElement>(main, 'input[aria-label="Search artifacts"]');
      input.value = value;
      input.dispatchEvent(new Event("input", { bubbles: true }));
      await settle();
    };
    return { main, section, toggle, names, search, readArtifactText };
  };

  it.each([DESK, PHONE])("stay folded with no preview until opened at %i", async (width) => {
    const { main, section, toggle, names, readArtifactText } = await mount(
      [...other, ...found],
      width,
    );
    await until(() => readArtifactText.mock.calls.length > 0);
    expect(names(main)).toEqual(["x.html", "flow.svg", "plan.md"]);
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(toggle.textContent).toContain("3");
    expect(section.querySelector("iframe, img, li")).toBeNull();
    expect(readArtifactText.mock.calls).toEqual([["t1", "r1", "docs/plan.md"]]);

    toggle.click();
    await until(() => names(section).length === 3);
    expect(names(section)).toEqual(["draft.md", "try.html", "shot.png"]);
    expect(readArtifactText).toHaveBeenCalledWith("t1", "r1", "scratch/draft.md");
    buttons(section, "Open full size")[1].click();
    await settle();
    const dialog = find(document.body, '[role="dialog"]');
    expect(find(dialog, "iframe").getAttribute("src")).toContain("try.html");
  });

  it("are searched and sorted too, and a match only there is said", async () => {
    const { main, section, toggle, names, search } = await mount([...other, ...found]);
    await search("scratch");
    expect(names(main)).toEqual([]);
    expect(main.textContent).toContain("No matching artifacts.");
    expect(main.textContent).toContain("3 other files match.");
    expect(toggle.textContent).toContain("3 of 3");
    toggle.click();
    await settle();
    const select = find<HTMLSelectElement>(main, 'select[aria-label="Sort by"]');
    select.value = "name";
    select.dispatchEvent(new Event("change", { bubbles: true }));
    await settle();
    expect(names(section)).toEqual(["draft.md", "shot.png", "try.html"]);
    await search("shot");
    expect(names(section)).toEqual(["shot.png"]);
    await search("nowhere");
    expect(toggle.textContent).toContain("0 of 3");
    expect(section.textContent).toContain("No matching files.");
  });

  it("stay reachable when the task has no file for the user", async () => {
    const { main, section, toggle, names, search } = await mount(other);
    expect(main.textContent).toContain("No file for you to open yet.");
    expect(main.textContent).not.toContain("No matching artifacts.");
    toggle.click();
    await until(() => names(section).length === 3);
    await search("nowhere");
    expect(main.textContent).toContain("No matching artifacts.");
  });

  it("say when a group reached its limit", async () => {
    const many = Array.from({ length: 200 }, (_, n) =>
      artifact({ path: `scratch/${n}.png`, kind: "image", for_user: false }),
    );
    const note = "Only the 200 most recent files are shown.";
    const { main, section, toggle } = await mount([...many, ...found]);
    expect(main.textContent).not.toContain(note);
    toggle.click();
    await until(() => section.textContent?.includes(note) === true);
  });
});

describe("reading the list again", () => {
  it("reads it on Refresh and not when the session's events move on", async () => {
    const listArtifacts = vi.fn(() => Promise.resolve(found));
    const { host, socket } = await mountApp("/tasks/t1/artifacts", {
      sessions: sessions(),
      api: { listArtifacts },
    });
    await until(() => listArtifacts.mock.calls.length >= 1);
    await settle();
    const reads = listArtifacts.mock.calls.length;

    // The running agent writes more events: the tasks list moves, the artifacts are not read.
    socket.emit(TOPIC_SESSIONS, {
      op: "session_upserted",
      session: makeSession("t1", 1000, {
        title: "Export invoices",
        status: "running",
        head_seq: 99,
        updated_at: 99,
      }),
    });
    await settle();
    expect(listArtifacts).toHaveBeenCalledTimes(reads);

    buttons(host, "Refresh")[0]!.click();
    await until(() => listArtifacts.mock.calls.length === reads + 1);
  });
});
