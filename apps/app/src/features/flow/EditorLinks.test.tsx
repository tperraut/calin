import { describe, expect, it } from "vite-plus/test";
import type { PathIndex } from "../../model/externalEditor";
import { mount, settle } from "../../test/render";
import { Blocks } from "./Blocks";
import type { ToolCall } from "./conversation";
import { Markdown } from "./Markdown";
import { PathIndexContext, pathIndexOf } from "./pathIndex";

const ROOT = "/code/api/.worktrees/x";
const index: PathIndex = { roots: [ROOT], files: new Set([`${ROOT}/src/foo.rs`]) };

const withIndex = (ui: () => ReturnType<typeof Markdown>) =>
  mount(() => <PathIndexContext value={() => index}>{ui()}</PathIndexContext>);

const links = (host: HTMLElement, scheme: string) =>
  [...host.querySelectorAll<HTMLAnchorElement>(`a[href^="${scheme}"]`)].map((a) =>
    a.getAttribute("href"),
  );

describe("editor links in a chat message", () => {
  it("links a known file in plain text and a path in inline code, at their line", async () => {
    const host = withIndex(() => (
      <Markdown text={"Fixed src/foo.rs:42 and `src/new.ts:7`, see `cargo test` and a/b."} />
    ));
    await settle();
    expect(links(host, "vscode://")).toEqual([
      `vscode://file${ROOT}/src/foo.rs:42`,
      `vscode://file${ROOT}/src/new.ts:7`,
    ]);
    expect(links(host, "zed://")).toEqual([
      `zed://file${ROOT}/src/foo.rs:42`,
      `zed://file${ROOT}/src/new.ts:7`,
    ]);
  });

  it("never passes an address an agent wrote through", async () => {
    const host = withIndex(() => (
      <Markdown
        text={"[x](vscode://file/etc/passwd) <vscode://file/etc/passwd> `vscode://file/a.rs`"}
      />
    ));
    await settle();
    expect(links(host, "vscode://")).toEqual([]);
    expect(links(host, "zed://")).toEqual([]);
  });

  it("links nothing without a session", async () => {
    const host = mount(() => <Markdown text="src/foo.rs and `src/new.ts`" />);
    await settle();
    expect(host.querySelectorAll("a")).toHaveLength(0);
  });
});

describe("editor links on a tool call", () => {
  it("links the files a call reads or writes", async () => {
    const call: ToolCall = {
      key: "c1",
      name: "Edit",
      kind: "edit",
      title: "src/foo.rs",
      status: "completed",
      interrupted: false,
      output: null,
      locations: [`${ROOT}/src/foo.rs`],
      ts: 0,
      permissions: [],
    };
    const host = mount(() => (
      <PathIndexContext value={() => index}>
        <Blocks
          blocks={[{ kind: "tools", key: "t", calls: [call] }]}
          agentName="a"
          agentColor="red"
          names={{ of: () => "a", color: () => "red" }}
          sessionId="s1"
          asks={() => <span />}
        />
      </PathIndexContext>
    ));
    await settle();
    host.querySelector<HTMLButtonElement>("button[aria-expanded]")?.click();
    await settle();
    expect(links(host, "vscode://")).toEqual([`vscode://file${ROOT}/src/foo.rs`]);
    expect(host.textContent).toContain("src/foo.rs");
  });
});

describe("pathIndexOf", () => {
  it("collects the worktrees and the files of tool calls and changes", () => {
    const found = pathIndexOf({
      repos: [{ id: "r1", path: ROOT }] as never,
      transcript: [
        {
          kind: "item",
          item: { content: { kind: "tool", locations: [`${ROOT}/a.rs`] } },
        },
      ] as never,
      changedFiles: [{ sessionRepoId: "r1", path: "b.rs" }] as never,
    });
    expect(found.roots).toEqual([ROOT]);
    expect([...found.files].sort()).toEqual([`${ROOT}/a.rs`, `${ROOT}/b.rs`]);
  });
});
