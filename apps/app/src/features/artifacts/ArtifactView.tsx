// One artifact at full size. The file is the agent's, so nothing here lets it act as the app:
// a page runs in a sandboxed frame (no `allow-same-origin`: an opaque origin with no cookie, no
// storage and no access to this app), a diagram or image is drawn by an `img`, where no script
// runs, and Markdown goes through the parser that never makes HTML.
import { artifactUrl } from "@calin/client/api/http";
import type { Artifact } from "@calin/client/gen/Artifact";
import {
  createEffect,
  createMemo,
  createSignal,
  Match,
  Show,
  Switch,
  useContext,
  type Accessor,
} from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Markdown } from "../flow/Markdown";
import { artifactName } from "./model";

/** A Markdown artifact's text: the card's preview and the full-size view read it the same way. */
export function useArtifactText(artifact: Accessor<Artifact>): {
  text: Accessor<string | undefined>;
  problem: Accessor<string | undefined>;
} {
  const { api } = useContext(AppDataContext);
  const [text, setText] = createSignal<string | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  // Through a memo: an effect does not compare, and the read must not start again for nothing.
  createEffect(createMemo(artifact), (artifact) => {
    let current = true;
    setText(undefined);
    api
      .readArtifactText(artifact.session_id, artifact.session_repo_id ?? undefined, artifact.path)
      .then(
        (read) => {
          if (current) setText(read);
        },
        (error: unknown) => {
          if (current) setProblem(messageOf(error));
        },
      );
    return () => {
      current = false;
    };
  });
  return { text, problem };
}

function MarkdownText(props: { artifact: Artifact }) {
  const { text, problem } = useArtifactText(() => props.artifact);
  return (
    <Show when={text()} fallback={<p class="text-muted">{problem() ?? "Loading…"}</p>}>
      {(read) => (
        <div class="mx-auto w-full max-w-3xl">
          <Markdown text={read()} />
        </div>
      )}
    </Show>
  );
}

/** The artifact, filling its box. */
export function ArtifactView(props: { artifact: Artifact }) {
  const url = () =>
    artifactUrl(
      props.artifact.session_id,
      props.artifact.session_repo_id ?? undefined,
      props.artifact.path,
    );
  return (
    <Switch>
      <Match when={props.artifact.kind === "html"}>
        <iframe
          src={url()}
          title={artifactName(props.artifact)}
          sandbox="allow-scripts"
          referrerpolicy="no-referrer"
          class="h-full min-h-96 w-full flex-1 rounded-box border border-line bg-white"
        />
      </Match>
      <Match when={props.artifact.kind === "markdown"}>
        <MarkdownText artifact={props.artifact} />
      </Match>
      <Match when={true}>
        <img
          src={url()}
          alt={artifactName(props.artifact)}
          class="mx-auto max-h-full max-w-full object-contain"
        />
      </Match>
    </Switch>
  );
}
