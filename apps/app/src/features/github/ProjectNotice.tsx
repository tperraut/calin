import type { ProjectProblem } from "@calin/client/gen/ProjectProblem";
import { Show } from "solid-js";
import { href } from "../../app/address";
import { copyText } from "../../app/clipboard";
import { Button } from "../../ui/Button";

/** A command to run on the server's machine, in the code font, with a button that copies it. */
export function Command(props: { command: string }) {
  return (
    <span class="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
      <code class="font-code text-mono">{props.command}</code>
      <Button size="small" onClick={() => void copyText(props.command)}>
        Copy command
      </Button>
    </span>
  );
}

/**
 * Above the issues, when the settings name a project that could not be read: why its columns are
 * missing. Muted, not an alert: a project that cannot be read is not a failure of the list.
 */
export function ProjectNotice(props: { problem: ProjectProblem }) {
  return (
    <p class="m-0 px-3 py-2 text-small text-muted desk:mb-3 desk:px-0 desk:py-0">
      Status, Sprint and Priority are hidden: {props.problem.message}.{" "}
      <Show when={props.problem.command}>
        {(command) => (
          <>
            Run <Command command={command()} /> on the server's machine.
          </>
        )}
      </Show>
      <Show when={props.problem.kind === "not_found"}>
        Check it in <a href={href({ view: "settings", page: "behaviour" })}>Settings, Behaviour</a>.
      </Show>
    </p>
  );
}
