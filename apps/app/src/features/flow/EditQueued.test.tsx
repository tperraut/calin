import { HttpError, type Api } from "@calin/client/api/http";
import { sessionTopic } from "@calin/client/api/socket";
import type { EventBody } from "@calin/client/gen/EventBody";
import type { WithdrawnMessage } from "@calin/client/gen/WithdrawnMessage";
import { makeEvent, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { mountApp, until } from "../../test/app";
import { joinedDraft, takeBack } from "./takeBack";

const session = makeSession("s1", 1000, { title: "Ship the health check", status: "running" });
const team = [makeTeamMember("s1", { agent_id: "a1", name: "Ship the health check" })];
const back = (text: string): WithdrawnMessage => ({ text, attachments: [] });

/** A conversation whose last messages, `queued`, wait in Calin for the agent's next step. */
async function withQueued(queued: string[], api: Partial<Api> = {}) {
  const { host, socket } = await mountApp("/tasks/s1?agent=a1", {
    sessions: [session],
    api: {
      getGraph: () => Promise.resolve(makeGraph()),
      getTeam: () => Promise.resolve(team),
      listCatalog: () => Promise.resolve([]),
      ...api,
    },
  });
  await until(() => socket.subscriberCount(sessionTopic("s1")) > 0);
  const topic = sessionTopic("s1");
  socket.emit(topic, { op: "subscribed", topic, head_seq: 1 + queued.length * 2 });
  let seq = 0;
  const emit = (body: EventBody, agent: string | null = null) => {
    seq += 1;
    socket.emit(topic, { op: "event", topic, event: makeEvent(seq, body, agent) });
    return `e${seq}`;
  };
  emit({ type: "user_message", text: "Plan it" });
  const ids = queued.map((text) => {
    const id = emit({ type: "user_message", text });
    emit({ type: "input_queued", input_id: id, until: "next_step" });
    return id;
  });
  await until(() => host.querySelectorAll('[data-part="queued"]').length === queued.length);
  const box = () => host.querySelector<HTMLTextAreaElement>('textarea[aria-label^="Message "]')!;
  return { host, emit, ids, box };
}

const press = (element: HTMLElement, key: string, init: KeyboardEventInit = {}) => {
  const event = new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init });
  element.dispatchEvent(event);
  flush();
  return event;
};
const type = (element: HTMLTextAreaElement, text: string) => {
  element.value = text;
  element.setSelectionRange(text.length, text.length);
  element.dispatchEvent(new Event("input", { bubbles: true }));
  flush();
};
const editButtons = (host: HTMLElement) =>
  host.querySelectorAll<HTMLButtonElement>('[aria-label="Edit this queued message"]');

describe("taking a queued message back", () => {
  it("puts it in the empty box on Arrow up, caret at the end, and drops it from the conversation", async () => {
    const withdrawMessage = vi.fn(() => Promise.resolve(back("Use the docs")));
    const { host, emit, ids, box } = await withQueued(["Use the docs"], { withdrawMessage });
    expect(press(box(), "ArrowUp").defaultPrevented).toBe(true);
    await until(() => box().value === "Use the docs");
    expect(withdrawMessage).toHaveBeenCalledWith("s1", ids[0]);
    await until(() => box().selectionStart === "Use the docs".length);
    expect(box().selectionEnd).toBe("Use the docs".length);
    emit({ type: "input_withdrawn", input_id: ids[0] });
    await until(() => host.querySelector('[data-part="queued"]') === null);
    expect(host.querySelector("main")?.textContent).not.toContain("Use the docs");
  });

  it("takes every queued message back on Arrow up, oldest first, a blank line between", async () => {
    const withdrawMessage = vi.fn((_session: string, input: string) =>
      Promise.resolve(back(input === "e2" ? "First" : "Second")),
    );
    const { ids, box } = await withQueued(["First", "Second"], { withdrawMessage });
    press(box(), "ArrowUp");
    await until(() => box().value === "First\n\nSecond");
    expect(withdrawMessage.mock.calls.map((call) => call[1])).toEqual(ids);
  });

  it("leaves Arrow up alone while the box has text or the list of commands is open", async () => {
    const withdrawMessage = vi.fn(() => Promise.resolve(back("x")));
    const { host, box } = await withQueued(["Use the docs"], {
      withdrawMessage,
      listCatalog: () =>
        Promise.resolve([
          { kind: "skill", name: "review", description: "", source: "user", path: null },
        ]),
    });
    type(box(), "draft");
    expect(press(box(), "ArrowUp").defaultPrevented).toBe(false);
    type(box(), "/");
    await until(() => host.querySelector('[role="listbox"]') !== null);
    press(box(), "ArrowUp");
    type(box(), "");
    press(box(), "ArrowUp", { shiftKey: true });
    await until(() => true);
    expect(withdrawMessage).not.toHaveBeenCalled();
  });

  it("offers nothing for a message the agent was written already", async () => {
    const withdrawMessage = vi.fn(() => Promise.resolve(back("x")));
    const { host, emit, ids, box } = await withQueued(["Use the docs"], { withdrawMessage });
    expect(editButtons(host)).toHaveLength(1);
    emit({ type: "input_queued", input_id: ids[0], until: "next_step", written: true });
    await until(() => editButtons(host).length === 0);
    // Still queued, as far as the note says, but no longer Calin's to give back.
    expect(host.querySelector('[data-part="queued"]')).not.toBeNull();
    press(box(), "ArrowUp");
    await until(() => true);
    expect(withdrawMessage).not.toHaveBeenCalled();
  });

  it("leaves the box empty and says so in a muted line when the agent took it meanwhile", async () => {
    const withdrawMessage = vi.fn(() =>
      Promise.reject(new HttpError(409, "the agent already has this message", true)),
    );
    const { host, box } = await withQueued(["Use the docs"], { withdrawMessage });
    press(box(), "ArrowUp");
    await until(() => host.querySelector('[data-part="taken-back"]') !== null);
    const line = host.querySelector<HTMLElement>('[data-part="taken-back"]')!;
    expect(line.textContent).toBe("The agent already has it: it stays sent.");
    expect(line.className).toContain("text-muted");
    expect(box().value).toBe("");
    // Nothing alarming: no error under the box.
    expect(host.textContent).not.toContain("Not taken back");
  });

  it("takes one message back with the Edit button on it, a phone-sized target", async () => {
    const withdrawMessage = vi.fn((_session: string, input: string) =>
      Promise.resolve(back(input === "e2" ? "First" : "Second")),
    );
    const { host, ids, box } = await withQueued(["First", "Second"], { withdrawMessage });
    const buttons = editButtons(host);
    expect(buttons).toHaveLength(2);
    expect(buttons[1].className).toContain("min-h-11");
    buttons[1].click();
    await until(() => box().value === "Second");
    expect(withdrawMessage).toHaveBeenCalledTimes(1);
    expect(withdrawMessage).toHaveBeenCalledWith("s1", ids[1]);
  });
});

describe("taking messages back, one after the other", () => {
  it("counts the ones the agent had, and stops at another failure", async () => {
    const api = {
      withdrawMessage: vi.fn((_session: string, input: string) => {
        if (input === "b") return Promise.reject(new HttpError(409, "handed", true));
        if (input === "c") return Promise.reject(new HttpError(500, "boom", true));
        return Promise.resolve(back(input));
      }),
    };
    expect(await takeBack(api, "s1", ["a", "b"])).toEqual({ back: [back("a")], handed: 1 });
    expect(await takeBack(api, "s1", ["a", "c", "d"])).toEqual({
      back: [back("a")],
      handed: 0,
      failed: "boom",
    });
  });

  it("adds what comes back after the box's text, a blank line between", () => {
    expect(joinedDraft("", [back("a"), back("b")])).toBe("a\n\nb");
    expect(joinedDraft("  mine \n", [back("a")])).toBe("mine\n\na");
    expect(joinedDraft("mine", [])).toBe("mine");
  });
});
