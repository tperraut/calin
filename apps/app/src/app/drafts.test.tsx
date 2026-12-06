import { createSignal, flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { mount } from "../test/render";
import { AppDataContext, type AppData } from "./data";
import { createDraft } from "./drafts";
import { createUiStore } from "./ui";

describe("a draft", () => {
  it("keeps what was just typed when its input gets fresh data under the same key", () => {
    // A question card gets a new block object with each event; its key reads the block.
    const [block, setBlock] = createSignal({ id: "q1" });
    let draft!: ReturnType<typeof createDraft>;
    const data = { ui: createUiStore() } as AppData;
    mount(() => (
      <AppDataContext value={data}>
        {(() => {
          draft = createDraft(() => `answer:${block().id}`);
          return <span>{draft.text()}</span>;
        })()}
      </AppDataContext>
    ));
    draft.set("Postgres, please");
    flush();
    // Before the delayed save: an event replaces the block, the key is the same.
    setBlock({ id: "q1" });
    flush();
    expect(draft.text()).toBe("Postgres, please");

    // Another key shows that key's own draft.
    setBlock({ id: "q2" });
    flush();
    expect(draft.text()).toBe("");
  });
});
