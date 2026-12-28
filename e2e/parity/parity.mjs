import { client, withServer } from "./server.mjs";
import { request, socket } from "./wire.mjs";
import { differences } from "./compare.mjs";
import { checkCoverage, routes } from "./routes.mjs";
import { scenarios } from "./scenarios.mjs";

const binaries = process.argv.slice(2);
if (binaries.length !== 2) throw new Error("Usage: node parity.mjs <binary-a> <binary-b>");
const source = routes();
const templates = source.map(route => [route, new RegExp("^" + route.replaceAll(".", "\\.").replace(/\{\w+\}/g, "[^/]+") + "$")]);
const unknown = "01ARZ3NDEKTSV4RRFFQ69G5FAV";

function unknownBody(pattern) {
  if (pattern.endsWith("/messages")) return { text: "missing" };
  if (pattern.includes("/permissions/")) return { decision: "allow" };
  if (pattern.includes("/questions/")) return { answer: "yes" };
  if (pattern.endsWith("/model")) return { model: "mock-1" };
  if (pattern.endsWith("/effort")) return { effort: "high" };
  if (pattern.endsWith("/title")) return { title: "Unknown" };
  if (pattern.endsWith("/repos")) return { repo_id: unknown };
  if (pattern.endsWith("/links")) return { repo_id: unknown, kind: "issue", number: 1 };
  if (pattern.endsWith("/commands")) return { checks: [] };
  if (pattern.endsWith("/sessions")) return { preset: "review", permission_mode: "autonomous" };
  if (pattern.endsWith("/file")) return { text: "missing", expected_hash: "missing" };
  if (pattern.endsWith("/advisor") || pattern.endsWith("/auto-resume")) return { enabled: false };
  return {};
}

async function matrix(s) {
  for (const route of source) {
    const [method, pattern] = route.split(" ");
    const path = pattern.replace(/\{\w+\}/g, unknown);
    const auth = s.headers();
    const bad = method === "GET" ? undefined : Buffer.from("{");
    const cases = [
      ["bad input", method, path + "?limit=bad&path=%FF&cols=no", auth, bad],
      ["unknown", method, path + "?id=" + unknown, auth, method === "GET" ? undefined : unknownBody(pattern)],
      ["anonymous", method, path, { origin: s.base }, bad],
      ["foreign origin", method, path, { ...auth, origin: "https://foreign.invalid" }, bad],
      ["foreign host", method, path, { ...auth, host: "foreign.invalid" }, bad],
      ["wrong method", "PATCH", path, auth],
      ["head", "HEAD", path, auth],
      ["slash", method, path + "/", auth, bad],
    ];
    const replies = await Promise.all(cases.map(([label, verb, target, headers, body]) => {
      const upgrade = verb === "GET" && path.endsWith("/ws") && label !== "slash";
      return upgrade
        ? socket(s.base, target, headers, ['{"op":"ping"}'], "pong")
        : request(s.base, verb, target, body, headers);
    }));
    cases.forEach(([label, verb, target], index) => s.log.add(label + " " + verb + " " + target, replies[index]));
  }
}

async function exercise(s) {
  const covered = new Set();
  const success = new Set();
  function record(method, path, reply) {
    const key = method + " " + path.split("?")[0];
    const route = templates.find(([, match]) => match.test(key))?.[0];
    if (route) covered.add(route);
    if (route && reply.status < 400) success.add(route);
    s.log.add(key.startsWith("GET /auth/callback") ? key : method + " " + path, reply);
  }
  const c = client(s, record);
  try {
    await c.login();
    await scenarios(c);
    return { log: s.log, covered, success };
  } catch (error) {
    return { log: s.log, error };
  }
}

async function guards(s) {
  const c = client(s);
  await c.login();
  await matrix(c);
  return { log: s.log };
}

let failures = 0;
const successes = new Set();
for (const mode of ["local", "public", "private"]) {
  for (const run of [exercise, guards]) {
    const pair = await Promise.allSettled(binaries.map(bin => withServer(bin, mode, run)));
    for (const side of pair) {
      if (side.status === "rejected" || side.value.error) {
        console.error(mode, run.name, side.reason ?? side.value.error);
        failures++;
      }
    }
    const [a, b] = pair.map(side => side.value);
    if (!a || !b) continue;
    const diff = differences(a.log, b.log);
    for (const line of diff) console.error(mode, line);
    failures += diff.length;
    console.log(mode, run.name, a.log.length, "requests,", diff.length, "differences");
    if (a.covered) {
      checkCoverage(source, a.covered);
      for (const route of a.success) successes.add(route);
    }
  }
}
console.log(source.length, "routes,", successes.size, "with success. Refusals only:", source.filter(r => !successes.has(r)).join(", "));
if (failures) process.exitCode = 1;
