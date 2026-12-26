import {
  createSocket,
  sessionTopic,
  TOPIC_SESSIONS,
  type SocketClient,
  type WebSocketLike,
} from "@calin/client/api/socket";
import type { ServerMsg } from "@calin/client/gen/ServerMsg";
import { fakeApi, FakeSocket, makeEvent, makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { createSignal, flush } from "solid-js";
import { describe, expect, it, vi } from "vite-plus/test";
import { AppDataContext, createAppData } from "../../app/data";
import { mountApp, until } from "../../test/app";
import { mount, unmountAll } from "../../test/render";
import { useSessionView } from "./useSessionView";

const topic = sessionTopic("s1");

function reader(socket: SocketClient, id = "s1", data = createAppData(fakeApi(), socket)) {
  const sessions = {
    ...data.sessions,
    get: (key: string) => data.sessions.get(key) ?? makeSession(key),
  };
  const [session, select] = createSignal<string | undefined>(id);
  let read!: ReturnType<typeof useSessionView>;
  function Reader() {
    read = useSessionView(session);
    return null;
  }
  mount(() => (
    <AppDataContext value={{ ...data, sessions }}>
      <Reader />
    </AppDataContext>
  ));
  return {
    ...read,
    select(next?: string) {
      select(next);
      flush();
    },
  };
}

function message(socket: FakeSocket, seq: number, id = "s1") {
  const topic = sessionTopic(id);
  const event = makeEvent(seq, { type: "user_message", text: `Message ${seq}` });
  socket.emit(topic, { op: "event", topic, event: { ...event, session_id: id } });
  flush();
}

function subscribed(socket: FakeSocket, head: number, id = "s1") {
  const topic = sessionTopic(id);
  socket.emit(topic, { op: "subscribed", topic, head_seq: head });
  flush();
}

describe("shared session views", () => {
  it("falls back to replay when a long session has no snapshot route", async () => {
    const socket = new FakeSocket();
    const getConversation = vi.fn().mockRejectedValue(new Error("Not found"));
    const data = createAppData(fakeApi({ getConversation }), socket);
    const stop = data.sessions.start();
    socket.emit(TOPIC_SESSIONS, {
      op: "session_upserted",
      session: makeSession("s1", 1000, { head_seq: 61 }),
    });
    flush();
    const chat = reader(socket, "s1", data);
    await until(() => socket.subscriberCount(topic) === 1);
    expect(getConversation).toHaveBeenCalledOnce();
    expect(socket.cursor(topic)).toBeUndefined();
    for (let seq = 1; seq <= 61; seq++) message(socket, seq);
    subscribed(socket, 61);
    expect(chat.view().transcript).toHaveLength(61);
    expect(chat.hasOlder()).toBe(false);
    stop();
  });

  it("discards a late snapshot after the last reader changes session", async () => {
    const socket = new FakeSocket();
    const getConversation = vi.fn(async () => ({
      head_seq: 100,
      recent_from: 50,
      events: [],
      has_older: true,
      prompts: 0,
      questions: 0,
    }));
    const data = createAppData(fakeApi({ getConversation }), socket);
    const stop = data.sessions.start();
    socket.emit(TOPIC_SESSIONS, {
      op: "session_upserted",
      session: makeSession("s1", 1000, { head_seq: 100 }),
    });
    flush();
    const chat = reader(socket, "s1", data);
    chat.select("s2");
    message(socket, 1, "s2");
    subscribed(socket, 1, "s2");
    await Promise.resolve();
    flush();
    expect(getConversation).toHaveBeenCalledOnce();
    expect(socket.subscriberCount(topic)).toBe(0);
    expect(chat.view().seq).toBe(1);
    expect(chat.hasOlder()).toBe(false);
    stop();
  });

  it("shares a cold read and keeps each live event once across the full-history cut", async () => {
    const socket = new FakeSocket();
    const events = Array.from({ length: 1001 }, (_, i) =>
      makeEvent(i + 1, { type: "user_message", text: `Message ${i + 1}` }),
    );
    const getConversation = vi.fn(async (_id: string, full = false) => ({
      head_seq: full ? 1001 : 1000,
      recent_from: full ? 1 : 999,
      prompts: full ? 1001 : 1000,
      questions: 0,
      events: full ? events : events.slice(998, 1000),
      has_older: !full,
    }));
    const data = createAppData(fakeApi({ getConversation }), socket);
    const stop = data.sessions.start();
    socket.emit(TOPIC_SESSIONS, {
      op: "session_upserted",
      session: makeSession("s1", 1000, { head_seq: 1000 }),
    });
    flush();
    const chat = reader(socket, "s1", data);
    const info = reader(socket, "s1", data);
    await vi.waitFor(() => {
      flush();
      expect(chat.caughtUp()).toBe(true);
    });
    expect(getConversation).toHaveBeenCalledTimes(1);
    expect(socket.cursor(topic)).toBe(1000);
    expect(chat.view().transcript).toHaveLength(2);
    expect(chat.hasOlder()).toBe(true);
    const first = chat.loadOlder();
    const second = info.loadOlder();
    message(socket, 1001);
    message(socket, 1002);
    await Promise.all([first, second]);
    flush();
    expect(getConversation).toHaveBeenCalledTimes(2);
    expect(getConversation).toHaveBeenLastCalledWith("s1", true);
    expect(info.view()).toBe(chat.view());
    expect(chat.view().transcript).toHaveLength(1002);
    expect(chat.view().seq).toBe(1002);
    expect(chat.view().traffic).toEqual({ prompts: 1002, questions: 0 });
    expect(chat.hasOlder()).toBe(false);
    stop();
  });

  it("publishes the whole replay once, then shares each live event until the last reader leaves", () => {
    const socket = new FakeSocket();
    const info = reader(socket);
    message(socket, 1);
    expect(info.view().seq).toBe(0);
    message(socket, 2);
    expect(socket.cursor(topic)).toBe(2);
    expect(info.view().seq).toBe(0);
    expect(info.caughtUp()).toBe(false);
    subscribed(socket, 2);
    expect(info.caughtUp()).toBe(true);
    expect(info.view().transcript).toHaveLength(2);
    const chat = reader(socket);
    expect(socket.subscriberCount(topic)).toBe(1);
    expect(chat.view()).toBe(info.view());
    expect(chat.caughtUp()).toBe(true);
    info.select();
    expect(info.view().seq).toBe(0);
    expect(info.caughtUp()).toBe(false);
    message(socket, 3);
    expect(chat.view().transcript).toHaveLength(3);
    unmountAll();
    expect(socket.subscriberCount(topic)).toBe(0);
  });

  it("resumes a recent view only on its own socket and session", () => {
    const socket = new FakeSocket();
    const first = reader(socket);
    message(socket, 1);
    subscribed(socket, 1);
    const original = first.view();
    unmountAll();
    const other = new FakeSocket();
    expect(reader(other).view().seq).toBe(0);
    expect(other.cursor(topic)).toBeUndefined();
    const chat = reader(socket);
    expect(chat.view()).toBe(original);
    expect(chat.caughtUp()).toBe(true);
    expect(socket.cursor(topic)).toBe(1);
    message(socket, 2);
    subscribed(socket, 2);
    expect(chat.view().transcript).toHaveLength(2);
    chat.select("s2");
    expect(chat.view().seq).toBe(0);
    expect(chat.caughtUp()).toBe(false);
    expect(socket.subscriberCount(topic)).toBe(0);
  });

  it.each(["cold", "cached"])(
    "keeps the known head after a stale acknowledgement on a %s open",
    (start) => {
      const socket = new FakeSocket();
      const data = createAppData(fakeApi(), socket);
      const stop = data.sessions.start();
      const chat = reader(socket, "s1", data);
      message(socket, 1);
      if (start === "cached") {
        subscribed(socket, 1);
        chat.select();
      }
      socket.emit(TOPIC_SESSIONS, {
        op: "session_upserted",
        session: makeSession("s1", 1000, { head_seq: 3 }),
      });
      flush();
      if (start === "cached") chat.select("s1");
      subscribed(socket, 1);
      expect(chat.caughtUp()).toBe(false);
      message(socket, 2);
      expect(chat.view().seq).toBe(0);
      message(socket, 3);
      expect(chat.caughtUp()).toBe(true);
      expect(chat.view().transcript).toHaveLength(3);
      stop();
    },
  );

  it("rejoins an active topic at its cursor without waiting for another subscribed frame", ({
    onTestFinished,
  }) => {
    const WebSocket = vi.fn(
      class {
        readyState = 1;
        onopen: WebSocketLike["onopen"] = null;
        onmessage: WebSocketLike["onmessage"] = null;
        onclose = null;
        onerror = null;
        send = vi.fn();
        close = vi.fn();
      },
    );
    const socket = createSocket({ WebSocket });
    onTestFinished(() => socket.close());
    const data = createAppData(fakeApi(), socket);
    const stop = data.sessions.start();
    const leave = socket.subscribe(topic, vi.fn());
    const chat = reader(socket, "s1", data);
    const wire = WebSocket.mock.instances[0]!;
    const push = (frame: ServerMsg) => {
      wire.onmessage?.(new MessageEvent("message", { data: JSON.stringify(frame) }));
      flush();
    };
    wire.onopen?.(new Event("open"));
    push({ op: "event", topic, event: makeEvent(1, { type: "user_message", text: "One" }) });
    push({ op: "subscribed", topic, head_seq: 1 });
    wire.send.mockClear();
    chat.select();
    chat.select("s1");
    expect(chat.caughtUp()).toBe(true);
    expect(chat.view().seq).toBe(1);
    chat.select();
    push({
      op: "session_upserted",
      session: makeSession("s1", 1000, { head_seq: 2 }),
    });
    chat.select("s1");
    expect(chat.caughtUp()).toBe(false);
    push({ op: "subscribed", topic, head_seq: 1 });
    expect(chat.caughtUp()).toBe(false);
    push({ op: "event", topic, event: makeEvent(2, { type: "user_message", text: "Two" }) });
    expect(chat.caughtUp()).toBe(true);
    expect(chat.view().transcript).toHaveLength(2);
    expect(wire.send).not.toHaveBeenCalled();
    leave();
    stop();
  });

  it("places New after the last visit once a gap closes at the announced head", async () => {
    const session = makeSession("s1", 1000, { status: "running" });
    const path = "/tasks/s1?agent=a1";
    const { host, socket } = await mountApp(path, {
      sessions: [session],
      api: {
        getGraph: async () => makeGraph(),
        getTeam: async () => [makeTeamMember("s1", { agent_id: "a1" })],
      },
    });
    await until(() => host.querySelector('[data-part="agent-header"]') !== null);
    message(socket, 1);
    subscribed(socket, 1);
    await until(() => host.textContent?.includes("Message 1") === true);
    const leave = socket.subscribe(topic, vi.fn(), () => 1);
    window.history.pushState(null, "", "/");
    window.dispatchEvent(new PopStateEvent("popstate"));
    await until(() => socket.subscriberCount(topic) === 1);
    socket.emit(TOPIC_SESSIONS, { op: "session_upserted", session: { ...session, head_seq: 3 } });
    window.history.pushState(null, "", path);
    window.dispatchEvent(new PopStateEvent("popstate"));
    await until(() => host.querySelector('[data-part="agent-header"]') !== null);
    message(socket, 3);
    expect(socket.resyncs).toEqual([{ topic, afterSeq: 1 }]);
    message(socket, 2);
    expect(host.querySelector('[data-part="new-mark"]')).toBeNull();
    message(socket, 3);
    await until(() => host.querySelector('[data-part="new-mark"]') !== null);
    expect(host.textContent).toMatch(/Message 1.*New.*Message 2.*Message 3/s);
    leave();
  });

  it("waits for the replay head when reopening a cached chat during reconnection", () => {
    const socket = new FakeSocket();
    socket.setState("open");
    const chat = reader(socket);
    message(socket, 1);
    subscribed(socket, 1);
    chat.select();
    socket.setState("reconnecting");
    chat.select("s1");
    expect(socket.cursor(topic)).toBe(1);
    expect(chat.caughtUp()).toBe(false);
    socket.setState("open");
    message(socket, 2);
    expect(chat.caughtUp()).toBe(false);
    subscribed(socket, 2);
    expect(chat.view().seq).toBe(2);
  });

  it("resumes an interrupted replay, skips duplicates and requests a missing range once", () => {
    const socket = new FakeSocket();
    const chat = reader(socket);
    message(socket, 1);
    chat.select();
    chat.select("s1");
    expect(socket.cursor(topic)).toBe(1);
    expect(chat.caughtUp()).toBe(false);
    const info = reader(socket);
    message(socket, 3);
    expect(socket.resyncs).toEqual([{ topic, afterSeq: 1 }]);
    message(socket, 2);
    socket.setState("reconnecting");
    expect(socket.cursor(topic)).toBe(2);
    socket.setState("open");
    message(socket, 2);
    subscribed(socket, 3);
    expect(info.caughtUp()).toBe(false);
    message(socket, 3);
    expect(chat.view().transcript).toHaveLength(3);
    expect(info.view()).toBe(chat.view());
    message(socket, 3);
    expect(chat.view().transcript).toHaveLength(3);
  });

  it("evicts only the oldest of five inactive sessions", () => {
    const socket = new FakeSocket();
    const chat = reader(socket);
    subscribed(socket, 0);
    const info = reader(socket, "s2");
    for (const id of ["s2", "s3", "s4", "s5", "s6"]) {
      info.select(id);
      message(socket, 1, id);
      subscribed(socket, 1, id);
    }
    info.select();
    expect(chat.caughtUp()).toBe(true);
    expect(socket.subscriberCount(topic)).toBe(1);
    info.select("s3");
    expect(info.view().seq).toBe(1);
    info.select("s2");
    expect(info.caughtUp()).toBe(false);
    expect(socket.cursor(sessionTopic("s2"))).toBeUndefined();
  });
});
