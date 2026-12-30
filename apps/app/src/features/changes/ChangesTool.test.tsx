import type { FileDiff } from "@calin/client/gen/FileDiff";
import type { RepoChanges } from "@calin/client/gen/RepoChanges";
import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import { deferred, makeSession } from "@calin/client/testing/fixtures";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, PHONE, until } from "../../test/app";
import { find, settle, unmountAll } from "../../test/render";
import { loadReview, reviewKey } from "./review";

const changes = (): RepoChanges[] => [
  {
    session_repo_id: "r1",
    name: "api",
    branch: "calin/pdf",
    base_ref: "abc",
    added: 2,
    removed: 1,
    files: [
      {
        path: "src/main.rs",
        old_path: null,
        status: "modified",
        added: 2,
        removed: 1,
        binary: false,
      },
    ],
  },
];

const diff = (): FileDiff => ({
  path: "src/main.rs",
  old_path: null,
  old: "fn main() {\n    todo!()\n}\n",
  new: "fn main() {\n    let rows = 1;\n    run(rows);\n}\n",
  binary: false,
  too_large: false,
});

const team = () => [
  makeSession("t1", 1000, { title: "Export invoices", status: "running" }),
  makeSession("c1", 2000, {
    title: "coder api",
    status: "running",
    parent_session_id: "t1",
    root_session_id: "t1",
  }),
];

const FILE_URL = "/tasks/t1/changes?panel=changes&file=api%2Fsrc%2Fmain.rs";

const lineButton = (host: HTMLElement, text: string) =>
  [...host.querySelectorAll<HTMLButtonElement>("main button")].find((button) =>
    button.textContent?.includes(text),
  ) as HTMLButtonElement;

const buttonNamed = (host: HTMLElement, name: string) =>
  [...host.querySelectorAll<HTMLButtonElement>("button")].find(
    (button) => button.textContent === name,
  ) as HTMLButtonElement;

async function comment(host: HTMLElement, line: string, text: string) {
  lineButton(host, line).click();
  await settle();
  const box = find<HTMLTextAreaElement>(host, 'textarea[aria-label="Comment on this line"]');
  box.value = text;
  box.dispatchEvent(new Event("input", { bubbles: true }));
  await settle();
  buttonNamed(host, "Add comment").click();
  await settle();
}

describe("the Changes tool", () => {
  const picker = (host: HTMLElement, repo = "api") =>
    find<HTMLSelectElement>(host, `select[aria-label="Compare ${repo} against"]`);
  const choose = async (select: HTMLSelectElement, value: string) => {
    select.value = value;
    expect(select.value).toBe(value);
    select.dispatchEvent(new Event("change", { bubbles: true }));
    await settle();
  };

  it("keeps the totals and diff on the selected branch across late reads and session refreshes", async () => {
    const lateList = deferred<RepoChanges[]>();
    const lateDiff = deferred<FileDiff>();
    const listBranches = vi.fn(() => Promise.resolve(["dev", "slow", "late"]));
    let revision = 4;
    const getDiff = vi.fn((_id: string, _repo: string, _path: string, target?: string) =>
      target === "slow"
        ? lateDiff.promise
        : Promise.resolve({ ...diff(), old: target ? `base ${revision}\n` : diff().old }),
    );
    const { host, socket } = await mountApp(FILE_URL, {
      sessions: team(),
      api: {
        listBranches,
        getChanges: (_id, targets) => {
          const target = targets?.r1;
          if (target === "late") return lateList.promise;
          return Promise.resolve(
            target ? [{ ...changes()[0], target, added: revision }] : changes(),
          );
        },
        getDiff,
      },
    });
    await until(() => lineButton(host, "todo!()") !== undefined);
    await choose(picker(host), "slow");
    await until(() => getDiff.mock.calls.some((args) => args[3] === "slow"));
    expect(lineButton(host, "todo!()")).toBeUndefined();
    await choose(picker(host), "late");
    await choose(picker(host), "dev");
    await until(() => lineButton(host, "base 4") !== undefined);
    lateList.resolve(changes());
    lateDiff.resolve(diff());
    await settle();
    expect(find(host, "main").textContent).toContain("Changes against dev");
    expect(find(host, "main").textContent).not.toContain("no pull request yet");
    expect(find(host, 'section[aria-label="api"] button').textContent).toContain("+4");
    expect(lineButton(host, "base 4")).toBeDefined();
    listBranches.mockClear();
    revision = 8;
    socket.emit(TOPIC_SESSIONS, {
      op: "session_upserted",
      session: { ...team()[0], head_seq: 42 },
    });
    await until(() => lineButton(host, "base 8") !== undefined);
    expect(find(host, 'section[aria-label="api"] button').textContent).toContain("+8");
    expect(listBranches).not.toHaveBeenCalled();
    listBranches.mockResolvedValue(["dev", "next"]);
    picker(host).focus();
    await until(() => picker(host).querySelector('option[value="next"]') !== null);
    await choose(picker(host), "");
    await until(() => lineButton(host, "todo!()") !== undefined);
  });

  it("remembers a phone choice per task and repo, including a clean repo, and recovers when the branch vanishes", async () => {
    let gone = false;
    const open = (id: string) =>
      mountApp(`/tasks/${id}/changes`, {
        sessions: [makeSession(id)],
        width: PHONE,
        api: {
          listBranches: () => Promise.resolve(gone ? [] : ["release/a"]),
          getChanges: (_task, targets) => {
            const clean = { ...changes()[0], files: [], added: 0, removed: 0 };
            return Promise.resolve([
              targets?.r1
                ? gone
                  ? { ...clean, base_ref: null }
                  : { ...changes()[0], target: targets.r1 }
                : clean,
              { ...clean, name: "lib", session_repo_id: "r2", target: targets?.r2 },
              { ...clean, name: "docs", session_repo_id: "r3", branch: null },
            ]);
          },
        },
      });
    const first = await open("t1");
    await until(() => first.host.querySelectorAll("select option").length >= 4);
    expect(first.host.querySelectorAll("select")).toHaveLength(2);
    await choose(picker(first.host), "release/a");
    await until(() => first.host.textContent?.includes("src/main.rs") === true);
    unmountAll();
    const other = await open("t2");
    await settle();
    expect(picker(other.host).value).toBe("");
    unmountAll();
    gone = true;
    const { host } = await open("t1");
    await until(() => host.textContent?.includes("Cannot compare against release/a") === true);
    expect(picker(host, "lib").value).toBe("");
    await choose(picker(host), "");
    await settle();
    expect(host.textContent).not.toContain("Cannot compare");
    expect(host.textContent).toContain("No change yet");
  });

  it("keeps a comment in progress when another repo changes comparison", async () => {
    const { host } = await mountApp(FILE_URL, {
      sessions: team(),
      api: {
        listBranches: () => Promise.resolve(["dev"]),
        getChanges: (_id, targets) =>
          Promise.resolve([
            ...changes(),
            { ...changes()[0], name: "lib", session_repo_id: "r2", target: targets?.r2 },
          ]),
        getDiff: () => Promise.resolve(diff()),
      },
    });
    await until(() => lineButton(host, "todo!()") !== undefined);
    lineButton(host, "todo!()").click();
    await settle();
    const box = find<HTMLTextAreaElement>(host, 'textarea[aria-label="Comment on this line"]');
    box.value = "Still typing";
    box.dispatchEvent(new Event("input", { bubbles: true }));
    await settle();
    await choose(picker(host, "lib"), "dev");
    await until(
      () =>
        find(host, 'section[aria-label="lib"]').textContent?.includes("Changes against dev") ===
        true,
    );
    expect(box.isConnected).toBe(true);
    expect(box.value).toBe("Still typing");
  });

  it("keeps removed-line drafts and closes the editor across comparisons and reloads", async () => {
    localStorage.setItem(
      reviewKey("t1"),
      JSON.stringify({
        comments: [
          {
            id: "legacy",
            repo: "api",
            path: "src/main.rs",
            code: "    todo!()",
            side: "old",
            line: 2,
            text: "Automatic note",
          },
        ],
      }),
    );
    let base = "first";
    const open = () =>
      mountApp(FILE_URL, {
        sessions: team(),
        api: {
          listBranches: () => Promise.resolve(["dev"]),
          getChanges: (_id, targets) =>
            Promise.resolve([{ ...changes()[0], target: targets?.r1, base_ref: base }]),
          getDiff: (_id, _repo, _path, branch) =>
            Promise.resolve(branch ? { ...diff(), old: "fn main() {\n    other()\n}\n" } : diff()),
        },
      });
    const { host } = await open();
    await until(() => host.textContent?.includes("Automatic note") === true);
    await comment(host, "let rows", "Working tree note");
    lineButton(host, "todo!()").click();
    await settle();
    expect(
      find<HTMLTextAreaElement>(host, 'textarea[aria-label="Comment on this line"]').value,
    ).toBe("Automatic note");
    await choose(picker(host), "dev");
    await until(() => lineButton(host, "other()") !== undefined);
    expect(host.querySelector('textarea[aria-label="Comment on this line"]')).toBeNull();
    expect(host.textContent).not.toContain("Automatic note");
    expect(host.textContent).toContain("Working tree note");
    await comment(host, "other()", "Dev note");
    expect(loadReview("t1").comments.map((c) => c.text)).toEqual([
      "Automatic note",
      "Working tree note",
      "Dev note",
    ]);
    unmountAll();
    const again = await open();
    await until(() => again.host.textContent?.includes("Dev note") === true);
    expect(again.host.textContent).not.toContain("Automatic note");
    base = "second";
    again.socket.emit(TOPIC_SESSIONS, {
      op: "session_upserted",
      session: { ...team()[0], head_seq: 42 },
    });
    await until(
      () =>
        lineButton(again.host, "other()") !== undefined &&
        !again.host.textContent?.includes("Dev note"),
    );
    await choose(picker(again.host), "");
    await until(() => again.host.textContent?.includes("Automatic note") === true);
    expect(again.host.textContent).not.toContain("Dev note");
    expect(buttonNamed(again.host, "Send 3 comments")).toBeDefined();
  });

  it("selects the first remaining file or clears the address for an empty comparison", async () => {
    const { host } = await mountApp(FILE_URL, {
      sessions: team(),
      api: {
        listBranches: () => Promise.resolve(["clean", "gone", "other"]),
        getChanges: (_id, targets) => {
          const target = targets?.r1;
          if (!target) return Promise.resolve(changes());
          if (target === "other")
            return Promise.resolve([
              { ...changes()[0], target, files: [{ ...changes()[0].files[0], path: "other.rs" }] },
            ]);
          const clean = { ...changes()[0], files: [], added: 0, removed: 0 };
          return Promise.resolve([
            target === "gone" ? { ...clean, base_ref: null } : { ...clean, target },
          ]);
        },
        getDiff: () => Promise.resolve(diff()),
      },
    });
    await until(() => lineButton(host, "todo!()") !== undefined);
    await choose(picker(host), "other");
    await until(() => window.location.search.includes("file=api%2Fother.rs"));
    await until(() => lineButton(host, "todo!()") !== undefined);
    await choose(picker(host), "clean");
    const main = find(host, "main");
    await until(() => !window.location.search.includes("file="));
    expect(main.textContent).toContain("No change yet.");
    expect(lineButton(host, "todo!()")).toBeUndefined();
    await choose(picker(host), "gone");
    await until(() => main.textContent?.includes("Cannot compare against gone") === true);
    expect(main.textContent).not.toContain("no change left");
    await choose(picker(host), "");
    await until(() => lineButton(host, "todo!()") !== undefined);
  });

  it("returns a phone to the list and keeps Automatic available when a file disappears", async () => {
    const { host } = await mountApp(FILE_URL, {
      sessions: team(),
      width: PHONE,
      api: {
        listBranches: () => Promise.resolve(["clean"]),
        getChanges: (_id, targets) =>
          Promise.resolve(
            targets?.r1
              ? [{ ...changes()[0], files: [], added: 0, removed: 0, target: targets.r1 }]
              : changes(),
          ),
        getDiff: () => Promise.resolve(diff()),
      },
    });
    await until(() => lineButton(host, "todo!()") !== undefined);
    await choose(picker(host), "clean");
    await until(() => !window.location.search.includes("file="));
    expect(host.textContent).toContain("No change yet");
    expect(host.textContent).not.toContain("api/src/main.rs");
    await choose(picker(host), "");
    await until(() => host.querySelector('main section[aria-label="api"] a') !== null);
    expect(window.location.search).not.toContain("file=");
  });

  it("shows the open file's diff, coloured by kind of line", async () => {
    const { host } = await mountApp(FILE_URL, {
      sessions: team(),
      api: { getChanges: () => Promise.resolve(changes()), getDiff: () => Promise.resolve(diff()) },
    });
    await until(() => lineButton(host, "let rows") !== undefined);
    expect(lineButton(host, "let rows").className).toContain("bg-diff-added-bg");
    expect(lineButton(host, "todo!()").className).toContain("bg-diff-removed-bg");
    expect(find(host, "main").textContent).toContain("api/src/main.rs");
  });

  it("names the branch the diff is against above the file", async () => {
    const { host } = await mountApp(FILE_URL, {
      sessions: team(),
      api: {
        getChanges: () => Promise.resolve([{ ...changes()[0], target: "dev" }]),
        getDiff: () => Promise.resolve(diff()),
      },
    });
    await until(() => lineButton(host, "let rows") !== undefined);
    expect(find(host, "main").textContent).toContain("Changes against dev (no pull request yet)");
  });

  it("opens the first changed file when none is named", async () => {
    const getDiff = vi.fn(() => Promise.resolve(diff()));
    await mountApp("/tasks/t1/changes", {
      sessions: team(),
      api: { getChanges: () => Promise.resolve(changes()), getDiff },
    });
    await until(() => window.location.search.includes("file="));
    expect(window.location.search).toBe("?panel=changes&file=api%2Fsrc%2Fmain.rs");
    await until(() => getDiff.mock.calls.length > 0);
    expect(getDiff).toHaveBeenCalledWith("t1", "r1", "src/main.rs", undefined);
  });

  it("collects line comments and sends them all at once to the planner despite a saved child recipient", async () => {
    localStorage.setItem(reviewKey("t1"), JSON.stringify({ target: "c1" }));
    const sendMessage = vi.fn(() => Promise.resolve());
    const { host } = await mountApp(FILE_URL, {
      sessions: team(),
      api: {
        getChanges: () => Promise.resolve(changes()),
        getDiff: () => Promise.resolve(diff()),
        sendMessage,
      },
    });
    await until(() => lineButton(host, "let rows") !== undefined);
    await comment(host, "let rows", "Name it row_count.");
    await comment(host, "todo!()", "Keep the todo for the PDF export.");
    expect(find(host, "main").textContent).toContain("You · not sent yet");

    expect(find(host, "main").textContent).not.toContain("Send to");
    expect(buttonNamed(find(host, "main"), "coder api")).toBeUndefined();
    expect(buttonNamed(find(host, "main"), "planner")).toBeUndefined();
    buttonNamed(host, "Send 2 comments").click();
    await settle();

    expect(sendMessage).toHaveBeenCalledExactlyOnceWith("t1", {
      text: [
        "Review of the changes: 2 comments. Please address each one.",
        "",
        "1. api/src/main.rs, line 2:",
        "   >     let rows = 1;",
        "   Name it row_count.",
        "",
        "2. api/src/main.rs, line 2 (removed):",
        "   >     todo!()",
        "   Keep the todo for the PDF export.",
      ].join("\n"),
    });
    expect(buttonNamed(host, "Sent to planner").disabled).toBe(true);
    expect(find(host, "main").textContent).toContain("You · sent to planner");
  });

  it("keeps drafts when the planner cannot receive messages even with a running child", async () => {
    const sessions = team();
    sessions[0].status = "preparing";
    const { host } = await mountApp(FILE_URL, {
      sessions,
      api: { getChanges: () => Promise.resolve(changes()), getDiff: () => Promise.resolve(diff()) },
    });
    await until(() => lineButton(host, "let rows") !== undefined);
    await comment(host, "let rows", "Keep this draft.");
    expect(buttonNamed(host, "Send 1 comment").disabled).toBe(true);
    expect(find(host, "main").textContent).toContain("The planner is unavailable");
    expect(loadReview("t1").comments[0].text).toBe("Keep this draft.");
  });

  it("keeps unsent comments in this browser across a reload", async () => {
    const api = {
      getChanges: () => Promise.resolve(changes()),
      getDiff: () => Promise.resolve(diff()),
    };
    const first = await mountApp(FILE_URL, { sessions: team(), api });
    await until(() => lineButton(first.host, "let rows") !== undefined);
    await comment(first.host, "let rows", "Name it row_count.");
    expect(localStorage.getItem(reviewKey("t1"))).toContain("row_count");

    const again = await mountApp(FILE_URL, { sessions: team(), api });
    await until(() => find(again.host, "main").textContent?.includes("row_count") === true);
    expect(buttonNamed(again.host, "Send 1 comment")).toBeDefined();
  });

  it("on a phone, lists files first and sends from a child URL to the planner", async () => {
    const sendMessage = vi.fn(() => Promise.resolve());
    const { host } = await mountApp("/tasks/c1/changes", {
      sessions: team(),
      width: PHONE,
      api: {
        getChanges: () => Promise.resolve(changes()),
        getDiff: () => Promise.resolve(diff()),
        sendMessage,
      },
    });
    await until(() => host.querySelector('main section[aria-label="api"] a') !== null);
    expect(window.location.search).toBe("");
    find<HTMLAnchorElement>(host, 'main section[aria-label="api"] a').click();
    await until(() => lineButton(host, "let rows") !== undefined);
    expect(find(host, "main").textContent).not.toContain("Send to");
    expect(buttonNamed(host, "No comment to send").disabled).toBe(true);
    await comment(host, "let rows", "Name it row_count.");
    buttonNamed(host, "Send 1 comment").click();
    await settle();
    expect(sendMessage).toHaveBeenCalledExactlyOnceWith("t1", {
      text: expect.stringMatching(/changes in child session c1:.*row_count/s),
    });
  });
});
