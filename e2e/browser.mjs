// Finds a Chromium-family browser to drive. Node built-ins only: the graph layout spike's
// scripts import it too, without the e2e dependencies installed.

import { spawnSync } from "node:child_process";
import { existsSync } from "node:fs";

/** The command that launches a Chromium-family browser, or null when none is installed. */
export function browserCommand() {
  const override = process.env.CALIN_E2E_BROWSER;
  // A path to a file is one word even with spaces, as macOS app paths have.
  if (override) return existsSync(override) ? [override] : override.split(" ").filter(Boolean);
  for (const name of ["chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "brave-browser"]) {
    if (spawnSync("sh", ["-c", `command -v ${name}`]).status === 0) return [name];
  }
  // macOS: the binary inside its bundle, never a symlink to it. Started from outside the bundle,
  // its helper processes cannot load the framework and the browser dies once DevTools attaches.
  for (const app of ["Chromium", "Google Chrome", "Brave Browser"]) {
    const binary = `/Applications/${app}.app/Contents/MacOS/${app}`;
    if (existsSync(binary)) return [binary];
  }
  // A Flatpak browser cannot read the profile directory unless it is granted.
  for (const app of ["com.brave.Browser", "org.chromium.Chromium", "com.google.Chrome"]) {
    if (spawnSync("flatpak", ["info", app]).status === 0) {
      return ["flatpak", "run", "--filesystem=home", "--filesystem=/tmp", app];
    }
  }
  return null;
}
