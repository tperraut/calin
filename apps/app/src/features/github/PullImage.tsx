import { safeHref } from "@calin/client/markdown";
import { createEffect, createMemo, createSignal, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";

const attachment =
  /^https:\/\/github\.com\/user-attachments\/assets\/([\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12})$/i;
const githubImage =
  /^https:\/\/(?:raw|user-images|private-user-images)\.githubusercontent\.com\/[^,\s]+$/i;

function imageSource(source = "") {
  const id = attachment.exec(source)?.[1];
  if (id) return { id };
  if (githubImage.test(source)) return { url: source };
  return undefined;
}

function visibleAttachment(
  element: () => HTMLAnchorElement | undefined,
  asset: () => string | undefined,
) {
  const { api } = useContext(AppDataContext);
  const [loaded, setLoaded] = createSignal<string>();
  createEffect(asset, (id) => {
    const link = element();
    if (!id || !link) return;
    const request = new AbortController();
    const reader = new FileReader();
    reader.onload = () => {
      if (typeof reader.result === "string") setLoaded(reader.result);
    };
    const observer = new IntersectionObserver((entries) => {
      if (!entries.some((entry) => entry.isIntersecting)) return;
      observer.disconnect();
      void api.getGitHubAttachment(id, request.signal).then(
        (blob) => {
          if (!request.signal.aborted) reader.readAsDataURL(blob);
        },
        () => setLoaded(undefined),
      );
    });
    observer.observe(link);
    return () => {
      observer.disconnect();
      request.abort();
      reader.abort();
    };
  });
  return loaded;
}

export function PullImage(props: { src: string; alt: string; dark?: string; link?: string }) {
  let link: HTMLAnchorElement | undefined;
  const [failed, setFailed] = createSignal(false);
  const label = () => (props.alt.trim() === "" ? "Image" : `Image: ${props.alt.trim()}`);
  const href = () => safeHref(props.link ?? "") ?? safeHref(props.src);
  const src = createMemo(() => imageSource(props.dark) ?? imageSource(props.src));
  const loaded = visibleAttachment(
    () => link,
    () => src()?.id,
  );
  return (
    <Show when={href()} fallback={label()}>
      {(url) => (
        <a
          ref={(element) => (link = element)}
          href={url()}
          target="_blank"
          rel="noopener noreferrer"
          class="text-accent"
        >
          <Show when={!failed() && (src()?.url ?? loaded())} fallback={label()}>
            {(source) => (
              <img
                alt={props.alt || label()}
                class="h-auto max-w-full"
                loading="lazy"
                decoding="async"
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
