import { afterEach, describe, expect, it } from "vite-plus/test";
import type { PullRequestState } from "../gen/PullRequestState";
import { mount, unmountAll } from "../test/render";
import { PullRequestBadges, pullStateClass, PullStateMark } from "./PullRequestState";

afterEach(unmountAll);

const states: PullRequestState[] = ["open", "draft", "merged", "closed"];

describe("PullStateMark", () => {
  it("says each state with its own icon and word, in GitHub's color of that state", () => {
    const seen = states.map((state) => {
      const mark = mount(() => <PullStateMark state={state} />).querySelector<HTMLElement>(
        "[data-pull-state]",
      );
      return {
        word: mark?.textContent,
        color: [...(mark?.classList ?? [])].find((name) => name.startsWith("text-pr-")),
        icon: mark?.querySelector("svg")?.innerHTML,
      };
    });
    expect(seen.map((one) => [one.word, one.color])).toEqual([
      ["Open", "text-pr-open"],
      ["Draft", "text-pr-draft"],
      ["Merged", "text-pr-merged"],
      ["Closed", "text-pr-closed"],
    ]);
    // Four states, four drawings: a state never rests on its color alone.
    expect(new Set(seen.map((one) => one.icon)).size).toBe(4);
  });

  it("shows a state a newer server sends under its wire name, in Pencil", () => {
    const state = "queued" as PullRequestState;
    const host = mount(() => <PullStateMark state={state} />);
    expect(host.textContent).toBe("queued");
    expect(pullStateClass(state)).toBe("text-muted");
    expect(pullStateClass(undefined)).toBe("text-muted");
  });
});

describe("PullRequestBadges", () => {
  it("puts the state first, then checks and review as words in their tones", () => {
    const host = mount(() => (
      <PullRequestBadges pull={{ state: "merged", checks: "passing", review: "approved" }} />
    ));
    expect([...host.children].map((one) => one.textContent)).toEqual([
      "Merged",
      "Checks passing",
      "Approved",
    ]);
    expect(host.querySelector("[data-pull-state]")?.className).toContain("text-pr-merged");
  });
});
