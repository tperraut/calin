import { Show } from "solid-js";
import { NotFoundPage } from "../../app/NotFoundPage";
import { useAddress } from "../../app/useAddress";
import { ArtifactView } from "./ArtifactView";
import { artifactMeta, artifactName } from "./model";
import { useTaskArtifacts } from "./useTaskArtifacts";

function HtmlArtifact(props: { task: string; open: string }) {
  const artifacts = useTaskArtifacts(() => props.task);
  const page = () => {
    const entry = artifacts.byKey(props.open);
    return entry?.kind === "html" ? entry : undefined;
  };
  const status = () =>
    artifacts.problem() ||
    (artifacts.list() === undefined ? "Loading…" : "This page is unavailable.");
  return (
    <main class="flex h-full flex-col overflow-y-auto">
      <Show when={page()} fallback={<p class="p-4 text-muted">{status()}</p>}>
        {(file) => (
          <>
            <header class="flex flex-none items-center gap-3 border-b border-line bg-panel px-4 py-2">
              <span class="flex-none font-semibold">Calin · Artifact</span>
              <h1 class="truncate text-small text-muted" title={artifactMeta(file())}>
                {artifactName(file())}
              </h1>
            </header>
            <ArtifactView artifact={file()} />
          </>
        )}
      </Show>
    </main>
  );
}

export function ArtifactPage() {
  const address = useAddress();
  const selection = () => {
    const here = address();
    return here.view === "artifact" ? here : undefined;
  };
  return (
    <Show when={selection()} keyed fallback={<NotFoundPage />}>
      {(selected) => <HtmlArtifact task={selected.task} open={selected.open} />}
    </Show>
  );
}
