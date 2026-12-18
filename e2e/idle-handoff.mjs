import { DESKTOP, PHONE, start } from "./harness.mjs";

export async function idleHandoff(binary, shots) {
  const env = await start({ binary, shots, serverEnv: () => ({ CALIN_IDLE_HANDOFF: "mock", CALIN_MOCK_DELAY_MS: "1" }) });
  try {
    const { api, check, base } = env;
    const desk = await env.open(DESKTOP, "desk");
    const { page } = desk;
    const task = await api("POST", "/sessions", { prompt: "Update the parser", permission_mode: "autonomous" });
    const id = task.body.session.id;
    const detail = async () => (await api("GET", `/sessions/${id}`)).body;
    const review = async () => {
      for (let i = 0; i < 150; i++) {
        const state = await detail();
        if (state.session.status === "review") return state.agents.filter((agent) => agent.kind === "process");
        await new Promise((resolve) => setTimeout(resolve, 100));
      }
      throw new Error("idle handoff never returned to review");
    };
    const [first] = await review();
    await page.goto(`${base}/tasks/${id}?agent=${first.id}`);
    const send = async (text) => {
      await page.getByRole("combobox", { name: /^Message / }).fill(text);
      const sent = page.waitForResponse((response) => response.url().endsWith(`/sessions/${id}/messages`));
      await page.getByRole("button", { name: "Send", exact: true }).click();
      if (!(await sent).ok()) throw new Error("follow-up refused");
      return review();
    };
    const kept = await send("/resume Keep the format");
    check("explicit resume keeps the original lead", kept.length === 1 && kept[0].id === first.id);
    const leads = await send("Check the parser");
    check("the same task has two distinct conversations", leads.length === 2 && leads[1].native_session_id !== first.native_session_id);
    await desk.bodyHas("Started a fresh conversation");
    const phone = await env.open(PHONE, "phone");
    await phone.page.goto(`${base}/tasks/${id}?agent=${leads[1].id}`);
    await phone.bodyHas("Started a fresh conversation");
    await phone.page.getByRole("combobox", { name: /^Message / }).waitFor();
    check("the new chat keeps the follow-up once", (await phone.page.getByText("Check the parser", { exact: true }).count()) === 1);
    check("handoff fits on a phone", await phone.page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1));
    await phone.shot("idle-handoff");
    check("both conversations render without errors", !desk.errors.length && !phone.errors.length);
    return env.results;
  } finally {
    await env.close();
  }
}
