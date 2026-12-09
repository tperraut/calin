import { href, parseAddress, type Address } from "./address";

type TaskAddress = Extract<Address, { view: "task" }>;

/** A task's address with nothing chosen yet: how a link to the task, or a typed `/tasks/:id`, opens it. */
export function isBare(address: TaskAddress): boolean {
  return (
    address.tool === "flow" &&
    address.agent === undefined &&
    address.panel === "info" &&
    address.file === undefined &&
    address.repo === undefined &&
    address.pull === undefined &&
    address.issue === undefined
  );
}

/** What is kept of a task's address: its path and query, to be read back with `restoredAddress`. */
export const placeOf = (address: TaskAddress): string =>
  // A pull request or issue open over the task is not a place to come back to.
  href({ ...address, pull: undefined, issue: undefined });

/** The address kept for `task`, only if it still reads as an address of that very task. */
export function restoredAddress(task: string, kept: string | undefined): string | undefined {
  if (kept === undefined) return undefined;
  const [path, search = ""] = kept.split("?");
  const parsed = parseAddress(path, search === "" ? "" : `?${search}`);
  return parsed.view === "task" && parsed.task === task && !isBare(parsed)
    ? href(parsed)
    : undefined;
}
