import { sessionTopic } from "@calin/client/api/socket";
import { makeEvent, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { describe, expect, it } from "vite-plus/test";
import { mountApp, until } from "../../test/app";
import { settle, unmountAll } from "../../test/render";

const session = makeSession("s1", 1000, { title: "Ship the health check", status: "running" });
const team = [makeTeamMember("s1", { agent_id: "a1", name: "Ship the health check" })];
const topic = sessionTopic("s1");

/** Opens the conversation on a server that holds the user's request and `replies` answers. */
async function visit(replies: number) {
  const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
    sessions: [session],
    api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
  });
  await until(() => socket.subscriberCount(topic) > 0);
  const say = (seq: number) =>
    socket.emit(topic, {
      op: "event",
      topic,
      event: makeEvent(
        seq,
        {
          type: "item_completed",
          item: {
            id: `t${seq}`,
            status: "completed",
            content: { kind: "text", text: `Answer ${seq}` },
          },
        },
        "a1",
      ),
    });
  socket.emit(topic, {
    op: "event",
    topic,
    event: makeEvent(1, { type: "user_message", text: "Please plan it" }, null),
  });
  for (let seq = 2; seq <= replies + 1; seq += 1) {
    // The frames of a replay do not come in one go: the screen settles between them.
    await settle();
    say(seq);
  }
  // As the server does (ws.rs): the replay first, then the frame that says it is complete.
  socket.emit(topic, { op: "subscribed", topic, head_seq: replies + 1 });
  await until(() => host.textContent?.includes(`Answer ${replies + 1}`) === true);
  await settle();
  return { host, say };
}

const mark = (host: HTMLElement) => host.querySelector('[data-part="new-mark"]');
/** What follows the mark, up to the end of the conversation. */
const afterMark = (host: HTMLElement) => {
  const range = document.createRange();
  range.setStartAfter(mark(host)!);
  range.setEndAfter(host.lastChild!);
  return range.toString();
};

describe("the New mark of a conversation", () => {
  it("shows where the user left, only on a visit that finds something new", async () => {
    // A first visit has nothing to compare with.
    const first = await visit(1);
    expect(mark(first.host)).toBeNull();
    // What arrives while the user reads is read, not new.
    first.say(3);
    await until(() => first.host.textContent?.includes("Answer 3") === true);
    expect(mark(first.host)).toBeNull();
    unmountAll();

    // Two more answers came while the user was away: the mark sits before the first of them.
    const second = await visit(4);
    expect(mark(second.host)?.getAttribute("role")).toBe("separator");
    expect(mark(second.host)?.textContent).toBe("New");
    const rest = afterMark(second.host);
    expect(rest).not.toContain("Answer 3");
    expect(rest).toContain("Answer 4");
    expect(rest).toContain("Answer 5");
    // It stays where it is while the user reads on.
    second.say(6);
    await until(() => second.host.textContent?.includes("Answer 6") === true);
    expect(second.host.querySelectorAll('[data-part="new-mark"]').length).toBe(1);
    expect(afterMark(second.host)).toContain("Answer 4");
    unmountAll();

    // Nothing new since: no mark.
    const third = await visit(5);
    expect(mark(third.host)).toBeNull();
  });
});
