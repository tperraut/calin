import { writeStored } from "@calin/client/storage";
import { makeSession } from "@calin/client/testing/fixtures";
import { makeGraph, makeTeamMember } from "@calin/client/testing/orchestration";
import { flush } from "solid-js";
import { describe, expect, it } from "vite-plus/test";
import { PANEL_SIZE, UI_KEY } from "../../app/ui";
import { mountApp, PHONE, until } from "../../test/app";
import { find } from "../../test/render";

const session = makeSession("s1", 1000, { title: "Ship it", status: "running" });
const team = [makeTeamMember("s1", { agent_id: "a1", name: "Ship it", role: "planner" })];

async function chat(width?: number) {
  const app = await mountApp("/tasks/s1?agent=a1", {
    sessions: [session],
    width,
    api: { getGraph: () => Promise.resolve(makeGraph()), getTeam: () => Promise.resolve(team) },
  });
  await until(() => app.host.querySelector("textarea") !== null);
  return app;
}
const handle = (host: HTMLElement) =>
  host.querySelector('[role="separator"][aria-label="Message box height"]');
const boxOf = (host: HTMLElement) => find(host, '[data-part="composer"]');

describe("the height of the message box", () => {
  it("has a handle on its top edge that changes the height and saves it", async () => {
    const { host, data } = await chat();
    const bar = handle(host) as HTMLElement;
    expect(bar.getAttribute("aria-orientation")).toBe("horizontal");
    expect(bar.getAttribute("aria-valuenow")).toBe(String(PANEL_SIZE.composer.initial));
    const point = (type: string, clientY: number) =>
      bar.dispatchEvent(new MouseEvent(type, { clientY, button: 0, bubbles: true }));
    point("pointerdown", 500);
    point("pointermove", 400);
    flush();
    expect(data.ui.panelSize("composer")).toBe(PANEL_SIZE.composer.initial + 100);
    expect(boxOf(host).style.getPropertyValue("--composer-height")).toBe("144px");
    point("pointerup", 400);
    expect(JSON.stringify(localStorage.getItem(UI_KEY))).toContain("144");
    bar.dispatchEvent(new MouseEvent("dblclick", { bubbles: true }));
    flush();
    expect(data.ui.panelSize("composer")).toBe(PANEL_SIZE.composer.initial);
  });

  it("uses the saved height when it opens", async () => {
    writeStored(UI_KEY, { panels: { composer: 220 } });
    const { host } = await chat();
    expect(boxOf(host).style.getPropertyValue("--composer-height")).toBe("220px");
    expect((handle(host) as HTMLElement).getAttribute("aria-valuenow")).toBe("220");
  });

  it("has no handle on a phone and ignores the saved height", async () => {
    writeStored(UI_KEY, { panels: { composer: 220 } });
    const { host } = await chat(PHONE);
    expect(handle(host)).toBeNull();
    expect(boxOf(host).style.getPropertyValue("--composer-height")).toBe("");
  });
});
