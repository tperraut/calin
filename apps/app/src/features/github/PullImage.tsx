import { safeHref } from "@calin/client/markdown";
import { createSignal, Show } from "solid-js";

const attachment =
  /^https:\/\/github\.com\/user-attachments\/assets\/[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/i;
const githubImage =
  /^https:\/\/(?:raw|user-images|private-user-images)\.githubusercontent\.com\/[^,\s]+$/i;

function imageUrl(source: string): string | undefined {
  return attachment.test(source) || githubImage.test(source) ? source : undefined;
}

export function PullImage(props: { src: string; alt: string; dark?: string; link?: string }) {
  const [failed, setFailed] = createSignal(false);
  const label = () => (props.alt.trim() === "" ? "Image" : `Image: ${props.alt.trim()}`);
  const href = () => safeHref(props.link ?? "") ?? safeHref(props.src);
  const src = () => imageUrl(props.dark ?? "") ?? imageUrl(props.src);
  return (
    <Show when={href()} fallback={label()}>
      {(url) => (
        <a href={url()} target="_blank" rel="noopener noreferrer" class="text-accent">
          <Show when={!failed() && src()} fallback={label()}>
            {(source) => (
              <img
                alt={props.alt || "Image"}
                class="h-auto max-w-full"
                loading="lazy"
                referrerpolicy="no-referrer"
                onError={() => setFailed(true)}
                src={source()}
              />
            )}
          </Show>
        </a>
      )}
    </Show>
  );
}
