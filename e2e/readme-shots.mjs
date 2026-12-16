// Usage: node readme-shots.mjs <path to calin binary> [output dir]
// Exit codes: 0 every picture was taken, 1 the run broke, 2 no browser available.
//
// Takes the pictures of the README (docs/screenshots) from the built binary in dry run, with a
// small invented product staged through the app's own API: the data is real, none of it is
// edited into the page. `make readme-shots` runs it and then shrinks the pictures.

import { resolve } from "node:path";
import { DESKTOP, NoBrowser, PHONE, screenshotDir, start } from "./harness.mjs";

const binary = resolve(process.argv[2] ?? "../target/debug/calin");
const shots = screenshotDir(process.argv[3], "readme");

// Slow enough that the last task is still working when its picture is taken.
process.env.CALIN_MOCK_DELAY_MS ??= "120";

let env;
try {
  env = await start({ binary, shots });
} catch (error) {
  if (error instanceof NoBrowser) {
    console.log(`\nREADME SHOTS SKIPPED: ${error.message}\n`);
    process.exit(2);
  }
  throw error;
}

const wait = (ms) => new Promise((r) => setTimeout(r, ms));

try {
  const { base, api, open, repo } = env;

  /** Waits until the session's status is one of `statuses` (the server's own words). */
  async function settled(id, ...statuses) {
    for (let i = 0; i < 480; i++) {
      const status = (await api("GET", `/sessions/${id}`)).body.session.status;
      if (statuses.includes(status)) return status;
      await wait(250);
    }
    throw new Error(`task ${id} never reached ${statuses.join("/")}`);
  }
  async function startTask(title, prompt, repos = [], extra = {}) {
    const made = await api("POST", "/sessions", {
      title,
      prompt,
      permission_mode: "autonomous",
      repos: repos.map((r) => ({ repo_id: r.id })),
      ...extra,
    });
    if (made.status !== 201) throw new Error(`could not start "${title}": ${JSON.stringify(made.body)}`);
    return made.body.session.id;
  }
  /** Writes a file in a task's worktree, as the editor does; a new file has no hash yet. */
  async function writeFile(task, sessionRepo, path, text) {
    const url = `/sessions/${task}/repos/${sessionRepo.id}/file?path=${encodeURIComponent(path)}`;
    const current = await api("GET", url);
    const done = await api("PUT", url, { text, expected_hash: current.status === 200 ? current.body.hash : undefined });
    if (done.status !== 200) throw new Error(`could not write ${path}: ${JSON.stringify(done.body)}`);
  }

  // The first browser pairs with the server; the API calls below need that.
  const desk = await open(DESKTOP, "desk");
  const { page } = desk;

  const apiRepo = await repo("api", {
    "README.md": "# api\n\nThe public HTTP API of Acme Notes.\n",
    "src/main.rs": 'mod limits;\n\nfn main() {\n    println!("api up");\n}\n',
    "src/limits.rs": "pub const REQUESTS_PER_MINUTE: u32 = 60;\n",
  });
  const web = await repo("web", {
    "README.md": "# web\n\nThe Acme Notes web client.\n",
    "src/App.tsx": "export const App = () => <main>Acme Notes</main>;\n",
    "src/api.ts": "export const get = (path: string) => fetch(`/api/${path}`);\n",
  });
  const docs = await repo("docs", {
    "README.md": "# docs\n\nGuides for Acme Notes.\n",
    "guide/deploy.md": "# Deploy\n\nRun the release script.\n",
  });

  // The task the pictures are about: a planner and two children, in two repos, from an issue.
  const lead = await startTask(
    "Add rate limiting to the public API",
    "Add rate limiting to the public API and show the limit in the web client. demo: orchestrate demo: note demo: steps",
    [apiRepo, web],
    { issue: { repo_id: apiRepo.id, number: 1 } },
  );
  await settled(lead, "review");
  const detail = (await api("GET", `/sessions/${lead}`)).body;
  const inApi = detail.repos.find((r) => r.name === "api");
  const inWeb = detail.repos.find((r) => r.name === "web");

  // The change itself, in both repos, written the way the editor saves.
  const limits = [
    "use std::collections::HashMap;",
    "use std::time::{Duration, Instant};",
    "",
    "/// Requests a client may make in one window.",
    "pub const REQUESTS_PER_MINUTE: u32 = 60;",
    "pub const WINDOW: Duration = Duration::from_secs(60);",
    "",
    "/// What a client has used in the current window.",
    "struct Usage {",
    "    since: Instant,",
    "    count: u32,",
    "}",
    "",
    "/// Counts requests per client and refuses the ones over the limit.",
    "#[derive(Default)]",
    "pub struct Limiter {",
    "    clients: HashMap<String, Usage>,",
    "}",
    "",
    "impl Limiter {",
    "    /// True when `client` may make one more request now.",
    "    pub fn allow(&mut self, client: &str) -> bool {",
    "        let now = Instant::now();",
    "        let entry = self.clients.entry(client.to_owned());",
    "        let usage = entry.or_insert(Usage {",
    "            since: now,",
    "            count: 0,",
    "        });",
    "        if now.duration_since(usage.since) >= WINDOW {",
    "            usage.since = now;",
    "            usage.count = 0;",
    "        }",
    "        usage.count += 1;",
    "        usage.count <= REQUESTS_PER_MINUTE",
    "    }",
    "",
    "    /// Requests left for `client` in this window.",
    "    pub fn remaining(&self, client: &str) -> u32 {",
    "        let used = self.clients.get(client).map_or(0, |usage| usage.count);",
    "        REQUESTS_PER_MINUTE.saturating_sub(used)",
    "    }",
    "}",
    "",
  ].join("\n");
  const middleware = [
    "use crate::limits::Limiter;",
    "",
    "/// Answers 429 with a Retry-After header when a client is over its limit.",
    "pub fn check(limiter: &mut Limiter, client: &str) -> Result<(), u16> {",
    "    if limiter.allow(client) { Ok(()) } else { Err(429) }",
    "}",
    "",
  ].join("\n");
  const app = [
    "import { RateLimit } from \"./RateLimit\";",
    "",
    "export const App = (props: { remaining: number }) => (",
    "  <main>",
    "    Acme Notes",
    "    <RateLimit remaining={props.remaining} />",
    "  </main>",
    ");",
    "",
  ].join("\n");
  const badge = [
    "export const RateLimit = (props: { remaining: number }) => (",
    "  <small class={props.remaining < 10 ? \"warn\" : \"\"}>",
    "    {props.remaining} requests left this minute",
    "  </small>",
    ");",
    "",
  ].join("\n");
  await writeFile(lead, inApi, "src/limits.rs", limits);
  await writeFile(lead, inApi, "src/middleware.rs", middleware);
  await writeFile(
    lead,
    inApi,
    "src/main.rs",
    'mod limits;\nmod middleware;\n\nfn main() {\n    println!("api up, {} requests per minute", limits::REQUESTS_PER_MINUTE);\n}\n',
  );
  await writeFile(lead, inWeb, "src/App.tsx", app);
  await writeFile(lead, inWeb, "src/RateLimit.tsx", badge);
  await writeFile(
    lead,
    inApi,
    "README.md",
    "# api\n\nThe public HTTP API of Acme Notes.\n\n## Rate limits\n\nEach client may make 60 requests per minute. Over the limit the API answers 429.\n",
  );
  await writeFile(
    lead,
    inApi,
    "tests/limits.rs",
    "#[test]\nfn the_sixty_first_request_is_refused() {\n    let mut limiter = api::limits::Limiter::default();\n    assert!((0..60).all(|_| limiter.allow(\"a\")));\n    assert!(!limiter.allow(\"a\"));\n}\n",
  );
  await writeFile(
    lead,
    inWeb,
    "src/api.ts",
    "export const get = (path: string) => fetch(`/api/${path}`);\nexport const remaining = (res: Response) => Number(res.headers.get(\"X-RateLimit-Remaining\"));\n",
  );
  const shipped = await api("POST", `/sessions/${lead}/ship`, {});
  if (![200, 202, 204].includes(shipped.status)) throw new Error(`could not ship: ${shipped.status}`);
  for (let i = 0; i < 80; i++) {
    const pulls = (await api("GET", `/sessions/${lead}/pull-requests`)).body ?? [];
    if (pulls.length >= 2) break;
    await wait(250);
  }

  // The other tasks of the list, in other states.
  const docsTask = await startTask("Update the deployment guide", "Describe the new release script.", [docs]);
  const flaky = await startTask("Fix the flaky login test", "Find out why the login test fails now and then. demo: ask", [apiRepo]);
  const theme = await startTask("Show the usage chart on the dashboard", "Add the usage chart.", [web]);
  await settled(docsTask, "review");
  await settled(flaky, "waiting");
  await api("POST", `/sessions/${theme}/pin`);
  // Started last, and slow: it is still working when the picture is taken.
  const working = await startTask("Migrate the settings page to the new form", "Move the settings page to the shared form. demo: steps", [web]);
  await wait(1500);

  await page.goto(`${base}/tasks/${lead}`);
  await wait(2500);
  await desk.shot("flow");

  await page.goto(`${base}/tasks/${lead}/changes?file=api/src/limits.rs`);
  await wait(2500);
  await desk.shot("changes");

  await page.goto(`${base}/tasks/${lead}/editor?file=api/src/limits.rs`);
  await page.locator(".cm-content").first().waitFor({ timeout: 15000 });
  await wait(1500);
  await desk.shot("editor");

  await page.goto(`${base}/tasks/${lead}/terminal`);
  const newTerminal = page.getByRole("button", { name: /New terminal/ });
  await newTerminal.waitFor({ timeout: 15000 });
  if ((await page.locator(".xterm").count()) === 0) await newTerminal.click();
  await page.waitForFunction(() => document.querySelector(".xterm-rows")?.textContent.trim(), null, { timeout: 15000 });
  await page.locator(".xterm").first().click();
  await wait(500);
  // A short prompt: the real one holds this machine's user name and temporary path.
  for (const line of [
    "export PS1='$ '; clear",
    "git log --oneline",
    "git show --stat --format=%s HEAD",
    "cat src/middleware.rs",
    "head -20 src/limits.rs",
  ]) {
    await page.keyboard.type(`${line}\n`);
    await wait(500);
  }
  await wait(1000);
  await desk.shot("terminal");

  const phone = await open(PHONE, "phone");
  await phone.page.goto(`${base}/tasks/${lead}`);
  await wait(2500);
  await phone.shot("task");

  console.log("errors:", JSON.stringify([...desk.errors, ...phone.errors]));
  void working;
} finally {
  await env.close();
}
