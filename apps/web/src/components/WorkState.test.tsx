import { afterEach, describe, expect, it } from "vite-plus/test";
import type { IssueState } from "@calin/client/gen/IssueState";
import type { PullRequestState } from "@calin/client/gen/PullRequestState";
import { mount, unmountAll } from "../test/render";
import {
  issueStateLook,
  PullRequestBadges,
  pullStateLook,
  stateClass,
  StateMark,
  type StateLook,
} from "./WorkState";

afterEach(unmountAll);

/** What a mark shows: its word, its color class and its drawing. */
function shown(look: StateLook) {
  const mark = mount(() => <StateMark look={look} />).querySelector<HTMLElement>("[data-state]");
  return {
    word: mark?.textContent,
    color: [...(mark?.classList ?? [])].find((name) => name.startsWith("text-")),
    icon: mark?.querySelector("svg")?.innerHTML,
  };
}

describe("pull request states", () => {
  it("say each state with its own icon and word, in GitHub's color of that state", () => {
    const states: PullRequestState[] = ["open", "draft", "merged", "closed"];
    const seen = states.map((state) => shown(pullStateLook(state)));
    expect(seen.map((one) => [one.word, one.color])).toEqual([
      ["Open", "text-state-open"],
      ["Draft", "text-state-neutral"],
      ["Merged", "text-state-done"],
      ["Closed", "text-state-closed"],
    ]);
    // Four states, four drawings: a state never rests on its color alone.
    expect(new Set(seen.map((one) => one.icon)).size).toBe(4);
  });

  it("show a state a newer server sends under its wire name, in Pencil", () => {
    const look = pullStateLook("queued" as PullRequestState);
    expect(shown(look).word).toBe("queued");
    expect(stateClass(look.color)).toBe("text-muted");
  });
});

describe("issue states", () => {
  it("are open in green, completed in purple, not planned in gray, each with GitHub's icon", () => {
    const seen = [
      issueStateLook({ state: "open" }),
      issueStateLook({ state: "closed", state_reason: "completed" }),
      issueStateLook({ state: "closed", state_reason: "not_planned" }),
    ].map(shown);
    expect(seen.map((one) => [one.word, one.color])).toEqual([
      ["Open", "text-state-open"],
      ["Closed", "text-state-done"],
      ["Not planned", "text-state-neutral"],
    ]);
    expect(new Set(seen.map((one) => one.icon)).size).toBe(3);
  });

  it("take a closed issue whose reason is not known for completed", () => {
    expect(issueStateLook({ state: "closed" })).toEqual(
      issueStateLook({ state: "closed", state_reason: "completed" }),
    );
    expect(issueStateLook({ state: "closed", state_reason: null }).color).toBe("done");
    expect(issueStateLook({ state: "reopened" as IssueState }).label).toBe("reopened");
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
    expect(host.querySelector("[data-state]")?.className).toContain("text-state-done");
  });
});
