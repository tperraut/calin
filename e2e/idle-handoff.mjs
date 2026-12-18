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
    const mobile = phone.page;
    await mobile.goto(`${base}/settings/behaviour`);
    const group = (screen, name) => screen.getByRole("group", { name, exact: true });
    const button = (screen, name) => screen.getByRole("button", { name, exact: true });
    await button(group(mobile, "Idle conversations"), "Ask every time").click();
    await button(group(mobile, "Recoverable check output"), "On").click();
    const saved = mobile.waitForResponse((response) =>
      response.url().endsWith("/settings") && response.request().method() === "PUT",
    );
    await button(mobile, "Save").click();
    const preferences = (await (await saved).json()).task_preferences;
    check("phone saves both task defaults", preferences.idle_handoff === "ask" && preferences.check_output === true);
    await phone.shot("task-defaults");
    await page.goto(`${base}/new`);
    await button(group(page, "Idle conversations"), "Use default (Ask every time)").waitFor();
    await button(group(page, "Recoverable check output"), "Off").click();
    await page.locator("textarea").fill("Check the parser again");
    const created = page.waitForResponse((response) =>
      response.url().endsWith("/sessions") && response.request().method() === "POST",
    );
    await button(page, "Start task").click();
    const request = (await created).request().postDataJSON();
    check("New Task sends only the explicit override", request.task_preferences?.check_output === false && !("idle_handoff" in request.task_preferences));
    await mobile.goto(`${base}/tasks/${id}?agent=${leads[1].id}`);
    const box = mobile.getByRole("combobox", { name: /^Message / });
    const dialog = mobile.getByRole("dialog", { name: "Start a fresh conversation?" });
    await box.fill("Confirm the changes");
    await button(mobile, "Send").click();
    await dialog.waitFor();
    await phone.shot("idle-choice");
    check("idle prompt fits on a phone", await mobile.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth + 1));
    await button(dialog, "Cancel").click();
    check("cancel keeps the unsent message", await box.inputValue() === "Confirm the changes");
    const confirm = async (label) => {
      await button(mobile, "Send").click();
      await dialog.waitFor();
      const accepted = mobile.waitForResponse((response) =>
        response.url().endsWith(`/sessions/${id}/messages`) && response.status() === 202,
      );
      await button(dialog, label).click();
      await accepted;
      return review();
    };
    const resumed = await confirm("Resume");
    check("resume keeps both existing conversations", resumed.length === 2);
    await box.fill("Try a fresh conversation");
    const changed = await confirm("Start fresh");
    check("only the chosen follow-up starts fresh", changed.length === 3);
    await page.goto(`${base}/tasks/${id}?panel=files`);
    const files = page.getByRole("region", { name: "Attached", exact: true });
    const choice = page.getByRole("dialog", { name: "Start a fresh conversation?" });
    await files.locator("input[type=file]").setInputFiles({
      name: "sample.txt", mimeType: "text/plain", buffer: Buffer.from("sample"),
    });
    await button(choice, "Cancel").click();
    await files.getByText("Not sent").waitFor();
    const link = files.getByRole("link", { name: "sample.txt" });
    check("cancel leaves the file unsent", (await link.count()) === 0);
    await button(files, "Send again").click();
    await button(choice, "Resume").click();
    await link.waitFor();
    check("retry attaches the file once", (await link.count()) === 1);
    check("both conversations render without errors", !desk.errors.length && !phone.errors.length);
    return env.results;
  } finally {
    await env.close();
  }
}
