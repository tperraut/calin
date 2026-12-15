import { For } from "solid-js";
import type { Toast } from "../app/toasts";
import { IconButton } from "./IconButton";

export function Toasts(props: { list: readonly Toast[]; onDismiss: (id: number) => void }) {
  return (
    <div
      data-part="toasts"
      class="pointer-events-none fixed inset-x-4 bottom-20 z-50 flex flex-col items-start gap-2 desk:right-auto desk:bottom-12 desk:max-w-md"
    >
      <For each={props.list}>
        {(toast) => (
          <div
            role={toast.tone === "error" ? "alert" : "status"}
            class={[
              "pointer-events-auto flex w-full items-start gap-2 rounded-box border bg-raised py-2 pr-2 pl-4 shadow-raised",
              toast.tone === "error" ? "border-error" : "border-line",
            ]}
          >
            <div class="flex min-w-0 flex-1 flex-col gap-1 self-center">
              <p class="m-0 wrap-anywhere">{toast.text}</p>
              <For each={toast.lines}>
                {(line) => <p class="m-0 text-small wrap-anywhere text-error">{line}</p>}
              </For>
            </div>
            <IconButton
              icon="close"
              label="Dismiss notification"
              tooltipPlacement="above"
              onClick={() => props.onDismiss(toast.id)}
            />
          </div>
        )}
      </For>
    </div>
  );
}
