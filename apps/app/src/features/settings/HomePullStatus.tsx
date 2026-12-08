// Under the home repo's folder: when it was last pulled and what it is on, how the last pull
// ended when it did not go well, when the next is due, and Pull now.
import type { HomePull } from "@calin/client/gen/HomePull";
import { createEffect, createSignal, onSettled, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { When } from "../github/Chips";
import { untilOf } from "./model";
import { pullNeedsAction, pullProblem } from "./homePull";

/** The status is read again this often while the page is open. */
const REFRESH_MS = 60_000;

/** `saved` turns true when the settings were just saved: the on/off choice may have changed. */
export function HomePullStatus(props: { saved: boolean }) {
  const { api } = useContext(AppDataContext);
  const [pull, setPull] = createSignal<HomePull | undefined>();
  const [now, setNow] = createSignal(Date.now());
  const [pulling, setPulling] = createSignal(false);
  const [problem, setProblem] = createSignal<string | undefined>();

  const take = (read: HomePull): void => {
    setNow(Date.now());
    setPull(read);
    setProblem(undefined);
  };
  const load = (): Promise<void> =>
    api.homePull().then(take, (error: unknown) => {
      setProblem(`The pull could not be read: ${messageOf(error)}`);
    });
  const pullNow = async (): Promise<void> => {
    setPulling(true);
    try {
      take(await api.pullHome());
    } catch (error) {
      setProblem(`Not pulled: ${messageOf(error)}`);
    } finally {
      setPulling(false);
    }
  };

  createEffect(
    () => props.saved,
    () => void load(),
  );
  onSettled(() => {
    const timer = setInterval(() => void load(), REFRESH_MS);
    return () => clearInterval(timer);
  });

  return (
    <div class="flex flex-col gap-2">
      <Show when={pull()}>
        {(read) => (
          <>
            <span>
              Last pull:{" "}
              <Show when={read().last_pulled_at} fallback={<span class="text-muted">not yet</span>}>
                {(at) => <When at={at()} now={now()} />}
              </Show>
              <Show when={read().head}>
                {(head) => (
                  <>
                    {" · "}
                    <code class="font-code text-mono">{head()}</code>
                  </>
                )}
              </Show>
            </span>
            <Show when={pullProblem(read())}>
              {(words) => (
                <span
                  class={[
                    "min-w-0 whitespace-pre-line break-words text-small",
                    pullNeedsAction(read()) ? "text-error" : "text-muted",
                  ]}
                >
                  {words()}
                </span>
              )}
            </Show>
            <Show when={read().enabled ? read().next_at : null}>
              {(at) => <span class="text-small text-muted">Next pull: {untilOf(at(), now())}</span>}
            </Show>
          </>
        )}
      </Show>
      <Show when={problem()}>
        {(why) => (
          <p role="alert" class="m-0 text-small text-error">
            {why()}
          </p>
        )}
      </Show>
      <div>
        <Button disabled={pulling() || pull()?.running === true} onClick={() => void pullNow()}>
          {pulling() || pull()?.running === true ? "Pulling…" : "Pull now"}
        </Button>
      </div>
    </div>
  );
}
