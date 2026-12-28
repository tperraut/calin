import { readFileSync } from "node:fs";

export function routes() {
  const rust = readFileSync(new URL("../../crates/calin-server/src/lib.rs", import.meta.url), "utf8");
  const paths = new Map(Array.from(rust.matchAll(/const (\w+): &str = "([^"]+)"/g), m => [m[1], m[2]]));
  const table = rust.split("fn api_routes()")[1].split("\n}")[0];
  const api = Array.from(table.matchAll(/\broute\(\s*(\w+),\s*(?:"([^"]+)"|(\w+)),/g), ([, verb, literal, name]) => {
    const path = literal ?? paths.get(name);
    if (!path) throw new Error("Unresolved route " + name);
    return verb.toUpperCase() + " " + paths.get("API_ROOT") + path;
  });
  const auth = Array.from(rust.matchAll(/\.route\("([^"]+)", (\w+)\(/g), ([, path, method]) => method.toUpperCase() + " " + path);
  if (!api.length || api.length !== table.match(/\broute\(/g).length || auth.length !== rust.match(/\.route\(\s*"/g).length)
    throw new Error("Cannot read the complete Rust route list");
  return [...api, ...auth, "GET /favicon.svg", "GET /tasks/example"];
}

export function checkCoverage(source, covered) {
  const missing = source.filter(route => !covered.has(route));
  if (missing.length) throw new Error("No dedicated scenario for " + missing.join(", "));
}
