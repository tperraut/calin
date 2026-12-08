import { TOPIC_SESSIONS } from "@calin/client/api/socket";
import { makeSession } from "@calin/client/testing/fixtures";
import { flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { mountApp, PHONE, until } from "../test/app";
import { find, settle } from "../test/render";

const tasks = () => [
  makeSession("s1", 1000, { title: "Export invoices as PDF", status: "waiting", updated_at: 5 }),
  makeSession("s2", 1000, { title: "Nightly dependency check", status: "running", updated_at: 4 }),
  makeSession("s3", 1000, { title: "Draft release notes", status: "review", updated_at: 3 }),
];

const placeholder = (host: HTMLElement) =>
  [...host.querySelectorAll<HTMLElement>("[data-placeholder]")].map(
    (element) => element.textContent,
  );

describe("the desk layout", () => {
  it("shows the top bar, both panels of a task and the status bar", async () => {
    const { host } = await mountApp("/tasks/s1", { sessions: tasks() });
    const top = find(host, "header");
    // The name and the version open the top bar, in its left corner: a way home. Then, at the
    // other end of the block over the left panel, Search and New task (buttons, not a field).
    const corner = [...(top.firstElementChild as HTMLElement).querySelectorAll("a")];
    expect(corner[0].textContent).toBe("Calin - v9.9.9");
    expect(corner[0].getAttribute("href")).toBe("/");
    expect(corner[0].className).toContain("flex-1");
    expect(corner.slice(1).map((button) => button.getAttribute("aria-label"))).toEqual([
      "Search",
      "New task",
    ]);
    expect(top.lastElementChild?.tagName).toBe("NAV");
    expect(find(host, "footer").textContent).not.toContain("Calin");
    expect(top.querySelector("input")).toBeNull();
    expect(find(top, 'a[aria-label="New task"]').getAttribute("href")).toBe("/new");
    expect(find(top, 'a[aria-label="Search"]').getAttribute("aria-keyshortcuts")).toBe("Control+K");
    expect(find(host, 'nav[aria-label="Open tasks"]').textContent).toContain(
      "Export invoices as PDF",
    );
    expect(find(host, 'nav[aria-label="Work"]').textContent).toContain("Current tasks");
    expect(find(host, 'aside[aria-label="Task details"] [aria-selected="true"]').textContent).toBe(
      "Info",
    );
    expect(find(host, 'a[aria-label="Flow"]').getAttribute("aria-selected")).toBe("true");
    const status = find(host, "footer").textContent;
    expect(status).toContain("1 running");
    expect(status).toContain("1 need you");
    expect(status).toContain("1 to review");
    expect(status).toContain("today ≈ $4.12");
    expect(status).not.toContain("5 h");
  });

  it("cuts a tab's title at 32 characters and keeps the whole title as its tooltip", async () => {
    const title = "there was an issue on pony client app, can you investigate?";
    const { host } = await mountApp("/tasks/s9", {
      sessions: [makeSession("s9", 1000, { title, status: "review", updated_at: 5 })],
    });
    const tab = find(host, 'nav[aria-label="Open tasks"] a');
    expect(tab.textContent).toBe("there was an issue on pony clien…");
    expect(tab.getAttribute("title")).toBe(title);
  });

  it("fills every screen: none shows a placeholder any more", async () => {
    const { host } = await mountApp("/tasks/s1/artifacts?panel=agents", { sessions: tasks() });
    expect(placeholder(host)).toEqual([]);
  });

  it("shows the settings menu in the left panel on a settings page", async () => {
    const { host } = await mountApp("/settings/doctor");
    const menu = find(host, 'nav[aria-label="Settings"]');
    expect(find(menu, 'a[aria-current="page"]').textContent).toBe("Doctor");
  });

  it("says when nothing lives at an address", async () => {
    const { host } = await mountApp("/nowhere");
    expect(find(host, "main").textContent).toContain("Nothing lives at this address.");
  });

  it("hides the left panel from the status bar, and remembers it", async () => {
    const { host } = await mountApp("/tasks/s1", { sessions: tasks() });
    find(host, 'button[aria-label="Show or hide the left panel"]').click();
    flush();
    expect(host.querySelector('nav[aria-label="Work"]')).toBeNull();
    expect(localStorage.getItem("calin.app.ui.v1")).toContain('"left":true');
  });

  it("resizes both panels from their separators, and remembers the sizes", async () => {
    const { host } = await mountApp("/tasks/s1", { sessions: tasks() });
    const press = (label: string, key: string) => {
      find(host, `[role="separator"][aria-label="${label}"]`).dispatchEvent(
        new KeyboardEvent("keydown", { key, bubbles: true }),
      );
      flush();
    };
    const work = find<HTMLElement>(host, 'nav[aria-label="Work"]');
    const details = find<HTMLElement>(host, 'aside[aria-label="Task details"]');
    expect(work.style.width).toBe("280px");
    expect(details.style.width).toBe("360px");
    press("Left panel", "ArrowRight");
    press("Right panel", "ArrowLeft");
    expect(work.style.width).toBe("296px");
    expect(find<HTMLElement>(host, "header > div").style.width).toBe("296px");
    expect(details.style.width).toBe("376px");
    expect(localStorage.getItem("calin.app.ui.v1")).toContain('"panels":{"left":296,"right":376}');
    find(host, '[role="separator"][aria-label="Right panel"]').dispatchEvent(
      new MouseEvent("dblclick", { bubbles: true }),
    );
    flush();
    expect(details.style.width).toBe("360px");
  });

  it("opens a new task on ALT N", async () => {
    const { host } = await mountApp("/", { sessions: tasks() });
    document.dispatchEvent(
      new KeyboardEvent("keydown", { code: "KeyN", altKey: true, bubbles: true }),
    );
    await until(() => location.pathname === "/new");
    expect(find(host, "main h1").textContent).toBe("New task");
  });
});

describe("the phone layout", () => {
  it("shows the task list as the inbox, with the five places at the bottom", async () => {
    const windows = [
      {
        name: "five_hour",
        used: 0.38,
        resets_at: Date.now() + 3 * 3_600_000 + 630_000,
        refused: false,
      },
      {
        name: "seven_day",
        used: 0.12,
        resets_at: Date.now() + 2 * 86_400_000 + 5 * 3_600_000 + 630_000,
        refused: false,
      },
    ];
    const { host } = await mountApp("/", {
      sessions: tasks(),
      width: PHONE,
      api: {
        getUsageLimits: () => Promise.resolve([{ runner: "claude", reported_at: 1, windows }]),
      },
    });
    expect(host.querySelector("footer")).toBeNull();
    const main = find(host, "main");
    // The same usage area as the status bar's, on its own line, with its refresh button.
    const group = find(main, '[data-provider="claude"]');
    expect(group.textContent).toContain("3 h 10");
    expect(group.textContent).toContain("2 d 5 h");
    expect(find(group, '[aria-label="5 hour limit: 38% used"]').textContent).toBe("38");
    expect(find(group, '[aria-label="7 day limit: 12% used"]').textContent).toBe("12");
    expect(find(main, 'button[aria-label="Refresh the usage"]').classList).toContain("min-h-11");
    expect(find(main, "a[data-usage-link]").getAttribute("href")).toBe("/settings/usage");
    const places = [...host.querySelectorAll('nav[aria-label="Sections"] a')];
    expect(places.map((place) => place.getAttribute("aria-label"))).toEqual([
      "Inbox",
      "GitHub: issues and pull requests",
      "New task",
      "Search",
      "Settings",
    ]);
    expect(places[0].getAttribute("aria-current")).toBe("page");
    expect(find(host, "h1").textContent).toBe("Calin");
    expect(find(host, "main").textContent).toContain("Export invoices as PDF");
    expect(find(host, "main").textContent).toContain("1 need you");
  });

  it("names the task in the top bar, with Back to the inbox", async () => {
    const { host } = await mountApp("/tasks/s1", { sessions: tasks(), width: PHONE });
    expect(find(host, "header h1").textContent).toBe("Export invoices as PDF");
    expect(find(host, "header a").getAttribute("href")).toBe("/");
    expect(host.querySelector('aside[aria-label="Task details"]')).toBeNull();
  });

  it("shows the settings menu as the settings page", async () => {
    const { host } = await mountApp("/settings", { width: PHONE });
    expect(find(host, 'section[aria-label="This machine"]').textContent).toContain("Doctor");
  });
});

describe("live tasks", () => {
  it("adds a task the socket announces, and reloads the list on each subscription", async () => {
    let reads = 0;
    const { host, socket } = await mountApp("/", {
      sessions: [],
      api: {
        listSessions: () => {
          reads += 1;
          return Promise.resolve([]);
        },
      },
    });
    expect(reads).toBe(1);
    socket.emit(TOPIC_SESSIONS, {
      op: "session_upserted",
      session: makeSession("s9", 1000, { title: "Arrived live", status: "running" }),
    });
    await settle();
    expect(find(host, 'nav[aria-label="Work"]').textContent).toContain("Arrived live");
    socket.emit(TOPIC_SESSIONS, { op: "subscribed", topic: TOPIC_SESSIONS, head_seq: 0 });
    await settle();
    expect(reads).toBe(2);
  });
});
