import type { Api } from "@calin/client/api/http";
import type { SendMessageRequest } from "@calin/client/gen/SendMessageRequest";
import { createEffect, createSignal, onCleanup, untrack } from "solid-js";
import { Dialog } from "../../ui/Dialog";
import { Button } from "../../ui/Button";

type Decision = "fresh" | "resume" | "cancel";

export function createFollowUp(api: Pick<Api, "sendMessage">, scope: () => string) {
  const [pending, setPending] = createSignal<{ resolve: (choice: Decision) => void }>();
  let sending = false;
  let disposed = false;

  function choose(choice: Decision) {
    untrack(pending)?.resolve(choice);
    setPending(undefined);
  }

  createEffect(scope, () => () => choose("cancel"));
  onCleanup(() => {
    disposed = true;
    choose("cancel");
  });

  async function send(id: string, message: SendMessageRequest): Promise<boolean> {
    if (sending || disposed) return false;
    sending = true;
    try {
      return await submit(id, message);
    } finally {
      sending = false;
    }
  }

  async function submit(id: string, message: SendMessageRequest): Promise<boolean> {
    const from = scope();
    const offer = await api.sendMessage(id, message);
    if (disposed || from !== scope()) return false;
    if (!offer) return true;
    const choice = await new Promise<Decision>((resolve) => setPending({ resolve }));
    if (choice === "cancel") return false;
    const idle = choice === "fresh" ? { fresh: offer.after_seq } : { resume: offer.after_seq };
    await api.sendMessage(id, { ...message, idle });
    return true;
  }

  const Prompt = () => (
    <Dialog open={!!pending()} label="Start a fresh conversation?" onClose={() => choose("cancel")}>
      <h2 class="m-0 text-title font-semibold">Start a fresh conversation?</h2>
      <p class="m-0">
        This task has a long conversation and has been idle. Start fresh with a short checkpoint, or
        resume with the full conversation.
      </p>
      <p class="m-0 text-small text-muted">
        Both choices keep your files and task history. Cancel keeps your message unsent.
      </p>
      <div class="flex flex-wrap justify-end gap-2">
        <Button onClick={() => choose("cancel")}>Cancel</Button>
        <Button onClick={() => choose("resume")}>Resume</Button>
        <Button variant="primary" onClick={() => choose("fresh")}>
          Start fresh
        </Button>
      </div>
    </Dialog>
  );

  return { send, Prompt };
}
