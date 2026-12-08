// Under the GitHub project field of Behaviour: the project's title when Calin can read it with the
// saved setting, else why not (the same reasons the issues page gives for its missing columns).
import type { ProjectView } from "@calin/client/gen/ProjectView";
import { createEffect, createSignal, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { sentenceOf } from "../github/model";
import { Command } from "../github/ProjectNotice";

/** `saved` turns true when the settings were just saved: the project may be another one. */
export function ProjectReading(props: { saved: boolean }) {
  const { api } = useContext(AppDataContext);
  const [view, setView] = createSignal<ProjectView | undefined>();
  const [failed, setFailed] = createSignal<string | undefined>();
  const load = (): Promise<void> => {
    setView(undefined);
    return api.getProject().then(
      (read) => {
        setView(read);
        setFailed(undefined);
      },
      (error: unknown) => {
        setFailed(messageOf(error));
      },
    );
  };
  createEffect(
    () => props.saved,
    () => void load(),
  );
  const why = () => failed() ?? view()?.problem ?? undefined;
  return (
    <Show when={view()?.configured !== false || failed() !== undefined}>
      <p class="m-0 text-small text-muted">
        <Show
          when={why()}
          fallback={
            <Show when={view()?.board?.title} fallback="Reading the project…">
              {(title) => (
                <>
                  Saved project: <span class="text-text">{title()}</span>
                </>
              )}
            </Show>
          }
        >
          {(reason) => (
            <>
              {sentenceOf(reason())}{" "}
              <Show when={view()?.command}>
                {(command) => (
                  <>
                    Run <Command command={command()} /> on the server's machine.
                  </>
                )}
              </Show>
            </>
          )}
        </Show>
      </p>
    </Show>
  );
}
