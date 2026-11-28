import { afterEach, describe, expect, it, vi } from "vite-plus/test";
import type { SessionRepo } from "../gen/SessionRepo";
import { repoStrip } from "../state/sessionRepos";
import { makePullRequest, makeSessionRepo } from "../test/fakes";
import {
  click,
  find,
  findByText,
  mount,
  PHONE,
  setViewportWidth,
  unmountAll,
} from "../test/render";
import { RepoStrip } from "./RepoStrip";

afterEach(unmountAll);

const repos = [
  makeSessionRepo("home", { primary: true, mode: "live" }),
  makeSessionRepo("api", { branch: "calin/health-1a2b3c" }),
  makeSessionRepo("docs", { mode: "read" }),
];

const changes = [
  {
    session_repo_id: "api",
    name: "api",
    branch: "calin/health-1a2b3c",
    base_ref: null,
    files: [
      {
        path: "a",
        old_path: null,
        status: "modified" as const,
        added: 12,
        removed: 3,
        binary: false,
      },
    ],
    added: 12,
    removed: 3,
  },
];

function setup(scope?: string) {
  const onScope = vi.fn<(repo: SessionRepo | undefined) => void>();
  const onAttach = vi.fn();
  const host = mount(() => (
    <RepoStrip
      entries={repoStrip(repos, changes, [makePullRequest("api", 7, { checks: "passing" })])}
      scope={scope}
      onScope={onScope}
      attaching={false}
      attachable={true}
      onAttach={onAttach}
    />
  ));
  const choice = (name: string): HTMLButtonElement =>
    findByText<HTMLButtonElement>(host, "button[aria-pressed]", name);
  return { host, onScope, onAttach, choice };
}

describe("RepoStrip on a wide screen", () => {
  it("has All repos and one entry per repo, primary first; All is chosen without a scope", () => {
    const { host, choice } = setup();
    const pressable = [...host.querySelectorAll("button[aria-pressed]")];
    expect(pressable[0].textContent).toContain("All repos");
    const names = pressable
      .slice(1)
      .map((one) => one.querySelector('[data-part="repo-name"]')?.textContent?.trim());
    expect(names).toEqual(["home", "api", "docs"]);
    expect(choice("All repos").getAttribute("aria-pressed")).toBe("true");
    expect(choice("api").getAttribute("aria-pressed")).toBe("false");
  });

  it("shows each repo's branch, lines, mode and pull request", () => {
    const { host, choice } = setup();
    const api = choice("api");
    expect(api.textContent).toContain("calin/health-1a2b3c");
    expect(api.textContent).toContain("12 added, 3 removed");
    expect(choice("home").textContent).toContain("primary");
    expect(choice("home").textContent).toContain("edited in place");
    expect(choice("docs").textContent).toContain("read only");
    const pullRequest = find(host, '[data-pull-request="7"]');
    expect(pullRequest.closest("li")?.textContent).toContain("Open");
    expect(pullRequest.closest("li")?.textContent).toContain("checks passing");
  });

  it("scopes to a repo when one is chosen, and back to all from All repos or the same repo", async () => {
    const all = setup();
    await click(all.choice("api"));
    expect(all.onScope).toHaveBeenLastCalledWith(repos[1]);
    unmountAll();
    const scoped = setup("api");
    expect(scoped.choice("api").getAttribute("aria-pressed")).toBe("true");
    expect(scoped.choice("All repos").getAttribute("aria-pressed")).toBe("false");
    await click(scoped.choice("api"));
    expect(scoped.onScope).toHaveBeenLastCalledWith(undefined);
    await click(scoped.choice("All repos"));
    expect(scoped.onScope).toHaveBeenLastCalledWith(undefined);
  });

  it("keeps Attach repo in reach", async () => {
    const { host, onAttach } = setup();
    await click(findByText(host, "button", "Attach repo"));
    expect(onAttach).toHaveBeenCalled();
  });
});

describe("RepoStrip on a phone", () => {
  it("folds into one control naming the scope, which opens the list", async () => {
    setViewportWidth(PHONE);
    const { host, onScope } = setup("api");
    const control = find<HTMLButtonElement>(host, 'button[aria-haspopup="dialog"]');
    expect(control.textContent).toContain("api");
    expect(host.querySelectorAll("button[aria-pressed]")).toHaveLength(0);
    await click(control);
    const sheet = find(host, "dialog");
    expect(sheet.querySelectorAll("button[aria-pressed]")).toHaveLength(4);
    await click(findByText(sheet, "button[aria-pressed]", "docs"));
    expect(onScope).toHaveBeenLastCalledWith(repos[2]);
    expect((host.querySelector("dialog") as HTMLDialogElement).open).toBe(false);
  });
});
