import { attachmentUrl } from "@calin/client/api/http";
import type { Attachment } from "@calin/client/gen/Attachment";
import { sizeWords } from "@calin/client/sizes";
import { For, Show } from "solid-js";
import { IconButton } from "../../ui/IconButton";
import type { Staging } from "./staging";

/** The paperclip: opens the file picker (several files) and stages what is chosen. */
export function AttachButton(props: { staging: Staging }) {
  let picker: HTMLInputElement | undefined;
  return (
    <>
      <IconButton
        icon="attach"
        variant="large"
        label="Attach a file"
        tooltipPlacement="above"
        onClick={() => picker?.click()}
      />
      <input
        ref={(element) => (picker = element)}
        type="file"
        multiple
        hidden
        aria-label="Choose files to attach"
        onChange={(event) => {
          props.staging.add(event.currentTarget.files);
          // The same file can be picked again.
          event.currentTarget.value = "";
        }}
      />
    </>
  );
}

/** The staged files as chips that wrap: name, size or progress or the refusal, and a remove button. */
export function AttachChips(props: { staging: Staging }) {
  return (
    <Show when={props.staging.items().length > 0}>
      <ul class="m-0 flex list-none flex-wrap gap-2 p-0" aria-label="Attached files">
        <For each={props.staging.items()} keyed={(one) => one.key}>
          {(one) => (
            <li
              data-state={one().state}
              class={[
                "flex max-w-full items-center gap-1 rounded-box border bg-window py-1 pr-1 pl-3",
                one().state === "failed" ? "border-error" : "border-line",
              ]}
            >
              <span class="min-w-0 break-all">{one().name}</span>
              <span
                class={[
                  "min-w-0 text-small break-words",
                  one().state === "failed" ? "text-error" : "text-muted",
                ]}
              >
                {one().state === "uploading"
                  ? "Sending…"
                  : one().state === "failed"
                    ? `Could not attach: ${one().error}`
                    : sizeWords(one().size)}
              </span>
              <IconButton
                icon="close"
                label={`Remove ${one().name}`}
                onClick={() => props.staging.remove(one())}
              />
            </li>
          )}
        </For>
      </ul>
    </Show>
  );
}

/**
 * The files a sent message carried, under it: an image as a thumbnail that opens the full
 * image, any other file as a chip that downloads it. A deleted file stays listed, struck, with
 * no link (workspace spec, section 1).
 */
export function SentAttachments(props: {
  sessionId: string;
  files: readonly Attachment[];
  deleted: readonly string[];
}) {
  const gone = (file: Attachment) => props.deleted.includes(file.id);
  return (
    <Show when={props.files.length > 0}>
      <ul data-part="attachments" class="m-0 flex list-none flex-wrap gap-2 p-0">
        <For each={props.files}>
          {(file) => (
            <li class="max-w-full">
              <Show
                when={!gone(file)}
                fallback={
                  <span class="text-small text-muted line-through">{file.name} (deleted)</span>
                }
              >
                <a
                  href={attachmentUrl(props.sessionId, file.id)}
                  target="_blank"
                  rel="noopener"
                  title={`${file.name} · ${sizeWords(file.size)}`}
                  class="flex max-w-full items-center gap-2 rounded-box border border-line bg-window text-small"
                >
                  <Show
                    when={file.content_type.startsWith("image/")}
                    fallback={
                      <span class="flex min-h-11 items-center gap-2 px-3 desk:min-h-8">
                        <span class="min-w-0 break-all">{file.name}</span>
                        <span class="text-muted">{sizeWords(file.size)}</span>
                      </span>
                    }
                  >
                    <img
                      src={attachmentUrl(props.sessionId, file.id)}
                      alt={file.name}
                      loading="lazy"
                      class="max-h-32 max-w-full rounded-box object-contain"
                    />
                  </Show>
                </a>
              </Show>
            </li>
          )}
        </For>
      </ul>
    </Show>
  );
}
