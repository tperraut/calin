import type { CheckState } from "@calin/client/gen/CheckState";
import type { SentCi } from "@calin/client/gen/SentCi";
import { createEffect, createSignal, Show, useContext } from "solid-js";
import { taskHref } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";

/**
 * Sends the failed jobs of a pull request's newest failed CI run, with the end of their log, to
 * an agent (`POST /repos/{id}/pull-requests/{number}/send-ci`): the newest linked task that
 * takes messages, else a new task started to fix it. Then says which one got it, as a link.
 * Shown only while the pull request's CI fails. The GitHub preview and the Ship tool show it.
 */
export function SendCi(props: {
  repoId: string;
  number: number;
  checks: CheckState;
  /** A phone: a full-width button. */
  wide?: boolean;
}) {
  const { api, sessions } = useContext(AppDataContext);
  const [busy, setBusy] = createSignal(false);
  const [sent, setSent] = createSignal<SentCi | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  // Another pull request in the same place: nothing of the first one stays.
  createEffect(
    () => `${props.repoId}#${props.number}`,
    () => {
      setSent(undefined);
      setProblem(undefined);
    },
  );

  const send = () => {
    if (busy()) return;
    setBusy(true);
    setProblem(undefined);
    const [repoId, number] = [props.repoId, props.number];
    // The user moved to another pull request meanwhile: the answer is not that one's.
    const same = () => repoId === props.repoId && number === props.number;
    api.sendFailingCi(repoId, number, {}).then(
      (result) => {
        setBusy(false);
        if (same()) setSent(result);
      },
      (error: unknown) => {
        setBusy(false);
        if (same()) setProblem(`Not sent: ${messageOf(error)}`);
      },
    );
  };

  /** The task the session belongs to, and how to name who got the CI. */
  const receiver = (result: SentCi) => {
    const session = sessions.get(result.session_id);
    const task = sessions.get(session?.root_session_id ?? result.session_id);
    const title = (one: typeof session) => (one === undefined ? "the task" : `“${one.title}”`);
    const agent =
      session !== undefined && task !== undefined && session.id !== task.id
        ? `${title(session)}, an agent of `
        : "";
    return { href: taskHref(task?.id ?? result.session_id), agent, task: title(task) };
  };

  return (
    <Show when={props.checks === "failing" || sent() !== undefined}>
      <div class="flex flex-col gap-1">
        <Button
          size={props.wide === true ? "normal" : "small"}
          class={props.wide === true ? "w-full" : "self-start"}
          disabled={busy() || sent() !== undefined}
          onClick={send}
        >
          {busy() ? "Sending…" : sent() === undefined ? "Send the failing CI to an agent" : "Sent"}
        </Button>
        <Show when={sent()}>
          {(result) => (
            <span role="status" class="text-small text-muted">
              {result().started ? "Started a new task to fix it: " : "Sent to "}
              {receiver(result()).agent}
              <a href={receiver(result()).href}>{receiver(result()).task}</a>
            </span>
          )}
        </Show>
        <Failure message={problem()} />
      </div>
    </Show>
  );
}
