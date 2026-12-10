// Settings, Notifications: which events send a push notification (`/push/preferences`), and how
// many browsers are subscribed.
import type { PushPreferences } from "@calin/client/gen/PushPreferences";
import { createSignal, onSettled, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Card, Field, Page } from "../../ui/Form";
import { Check } from "../../ui/Check";
import { Note } from "./controls";
import type { Notice } from "./store";

const EVENTS: readonly { key: keyof PushPreferences; label: string }[] = [
  { key: "waiting", label: "A task needs you" },
  { key: "review", label: "A task is ready to review" },
  { key: "failed", label: "A task failed" },
  { key: "merged", label: "A pull request was merged" },
];

/** `/settings/notifications`. */
export function NotificationsPage() {
  const { api } = useContext(AppDataContext);
  const [saved, setSaved] = createSignal<PushPreferences | undefined>();
  const [draft, setDraft] = createSignal<PushPreferences | undefined>();
  const [subscribed, setSubscribed] = createSignal<number | undefined>();
  const [notice, setNotice] = createSignal<Notice | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  onSettled(() => {
    api.getPushPreferences().then(
      (stored) => {
        setSaved(stored);
        setDraft(stored);
      },
      (error: unknown) => setProblem(messageOf(error)),
    );
    api.listPushSubscriptions().then(
      (list) => setSubscribed(list.length),
      () => undefined,
    );
  });
  const dirty = () => JSON.stringify(draft()) !== JSON.stringify(saved());
  const save = async () => {
    const body = draft();
    if (body === undefined) return;
    setNotice({ kind: "saving", text: "Saving…" });
    try {
      const stored = await api.putPushPreferences(body);
      setSaved(stored);
      setDraft(stored);
      setNotice({ kind: "saved", text: "Saved." });
    } catch (error) {
      setNotice({ kind: "failed", text: `Not saved: ${messageOf(error)}` });
    }
  };
  return (
    <Page
      title="Notifications"
      lead="Which events send a notification to the browsers that asked for them."
    >
      <Show when={problem()}>
        {(why) => (
          <p role="alert" class="m-0 text-error">
            Notifications are not available here: {why()}
          </p>
        )}
      </Show>
      <Show when={draft()}>
        {(preferences) => (
          <>
            <Card title="Send a notification when">
              <Field label="Events">
                {EVENTS.map((event) => (
                  <Check
                    label={event.label}
                    checked={preferences()[event.key]}
                    onChange={(checked) => {
                      setDraft({ ...preferences(), [event.key]: checked });
                      setNotice(undefined);
                    }}
                  />
                ))}
              </Field>
              <Note>
                {subscribed() === undefined
                  ? ""
                  : `${subscribed()} browser${subscribed() === 1 ? " is" : "s are"} subscribed. `}
                Subscribing this browser is not in the new app yet.
              </Note>
            </Card>
            <div class="flex flex-wrap items-center gap-3">
              <Button
                variant="primary"
                disabled={!dirty() || notice()?.kind === "saving"}
                onClick={() => void save()}
              >
                Save
              </Button>
              <Show when={notice()}>
                {(shown) => (
                  <span
                    role={shown().kind === "failed" ? "alert" : "status"}
                    class={
                      shown().kind === "failed" ? "text-small text-error" : "text-small text-done"
                    }
                  >
                    {shown().text}
                  </span>
                )}
              </Show>
            </div>
          </>
        )}
      </Show>
    </Page>
  );
}
