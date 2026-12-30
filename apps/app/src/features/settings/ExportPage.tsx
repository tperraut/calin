// Settings, Export and import: this browser's layout and the server's settings, in one JSON file
// that another browser or machine can read. The layout part follows `CONFIG_KEYS` (app/ui.ts), so
// a new configuration key needs nothing here. Credentials and working state are never in the file.
import { createMemo, createSignal, For, Show, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Card, Page } from "../../ui/Form";
import {
  buildConfig,
  configFileName,
  diffSettings,
  parseConfig,
  settingsPatch,
  type ParsedConfig,
} from "./configFile";
import { Check } from "../../ui/Check";
import { NotPairedNote, Note } from "./controls";
import { useSettingsStore } from "./store";

/** A file bigger than this is not a configuration. */
const MAX_FILE_BYTES = 1_000_000;

/** Words for the layout keys; a key without one shows under its own name. */
const LAYOUT_LABELS: Readonly<Record<string, string>> = {
  folded: "Folded sections",
  hidden: "Hidden panels",
  lists: "Issue and pull request views (mine, sort)",
  panels: "Panel sizes",
  columns: "Column widths",
  columnOrder: "Column order",
  shortcuts: "Changed shortcuts",
};

const entriesOf = (value: unknown): number =>
  typeof value === "object" && value !== null ? Object.keys(value).length : 1;

/** Saves `text` as a file through a link to a temporary address; the file lands in Downloads. */
function download(name: string, text: string): void {
  const url = URL.createObjectURL(new Blob([text], { type: "application/json" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  document.body.append(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(url);
}

/** `/settings/export`. */
export function ExportPage() {
  const { ui, api, health } = useContext(AppDataContext);
  const store = useSettingsStore();
  const [withLayout, setWithLayout] = createSignal(true);
  const [withServer, setWithServer] = createSignal(true);
  const [exported, setExported] = createSignal<{ kind: "ok" | "failed"; text: string }>();

  const exportFile = async (): Promise<void> => {
    setExported(undefined);
    try {
      const now = new Date();
      const name = configFileName(now);
      const file = buildConfig({
        interface: withLayout() ? ui.config() : undefined,
        server: withServer() ? await api.getSettings() : undefined,
        appVersion: health()?.version,
        now,
      });
      download(name, `${JSON.stringify(file, null, 2)}\n`);
      setExported({ kind: "ok", text: `Saved as ${name}.` });
    } catch (error) {
      setExported({ kind: "failed", text: `Not exported: ${messageOf(error)}` });
    }
  };

  const [parsed, setParsed] = createSignal<ParsedConfig>();
  const [refusal, setRefusal] = createSignal<string>();
  const [result, setResult] = createSignal<{ kind: "ok" | "failed"; text: string }>();
  const [applyLayout, setApplyLayout] = createSignal(true);
  const [applyOthers, setApplyOthers] = createSignal(true);
  // The paths are the machine's, not the settings': whose machine the file comes from is unknown,
  // so the choice is the user's.
  const [applyPaths, setApplyPaths] = createSignal(false);

  const changes = createMemo(() => {
    const incoming = parsed()?.server;
    const current = store.saved();
    return incoming === undefined || current === undefined ? [] : diffSettings(current, incoming);
  });
  const pathChanges = () => changes().filter((change) => change.path);
  const otherChanges = () => changes().filter((change) => !change.path);

  const readFile = async (file: File | undefined): Promise<void> => {
    setParsed(undefined);
    setRefusal(undefined);
    setResult(undefined);
    if (file === undefined) return;
    if (file.size > MAX_FILE_BYTES) {
      setRefusal("This file is too big to be a Calin configuration.");
      return;
    }
    const read = parseConfig(await file.text());
    if (read.ok) setParsed(read.config);
    else setRefusal(read.message);
  };

  const apply = async (): Promise<void> => {
    const file = parsed();
    if (file === undefined) return;
    setResult(undefined);
    // A browser that may not save settings sends none; the page already says why.
    const may = store.canSave();
    const patch = settingsPatch(changes(), {
      others: applyOthers() && may,
      paths: applyPaths() && may,
    });
    // The server first: when it refuses, nothing of this browser has changed either.
    if (Object.keys(patch).length > 0) {
      const why = await store.saveStored(patch);
      if (why !== undefined) {
        setResult({ kind: "failed", text: `The server did not keep the settings: ${why}` });
        return;
      }
    }
    const layout = applyLayout() ? file.interface : undefined;
    if (layout !== undefined) ui.applyConfig(layout);
    setParsed(undefined);
    setResult({
      kind: "ok",
      text:
        [
          layout === undefined ? undefined : "This browser's layout is applied.",
          Object.keys(patch).length === 0 ? undefined : "The server's settings are saved.",
        ]
          .filter((line) => line !== undefined)
          .join(" ") || "Nothing was changed.",
    });
  };

  return (
    <Page
      title="Export and import"
      lead="Move your configuration to another browser or machine, or keep a copy. It is one JSON file."
    >
      <Card title="Export">
        <div class="flex flex-col gap-3 p-4">
          <Check label="This browser's layout" checked={withLayout()} onChange={setWithLayout} />
          <span class="pl-7 text-small text-muted desk:pl-6">
            Column widths and order, sorts and views of the issue and pull request tables, folded
            sections, panel sizes and hidden panels, changed shortcuts.
          </span>
          <Check label="This server's settings" checked={withServer()} onChange={setWithServer} />
          <span class="pl-7 text-small text-muted desk:pl-6">
            What the Settings pages hold: repos and folders, default runner, models and permissions,
            roles, GitHub reading, fallback order.
          </span>
          <div class="flex flex-wrap items-center gap-3">
            <Button
              variant="primary"
              disabled={!withLayout() && !withServer()}
              onClick={() => void exportFile()}
            >
              Export the configuration
            </Button>
            <Show when={exported()}>
              {(shown) => (
                <span
                  role={shown().kind === "failed" ? "alert" : "status"}
                  class={[
                    "min-w-0 text-small",
                    shown().kind === "failed" ? "text-error" : "text-done",
                  ]}
                >
                  {shown().text}
                </span>
              )}
            </Show>
          </div>
        </div>
        <Note>
          Never exported: drafts, open tasks, where you were in each task, review comments, this
          browser's pairing, sign-in, device tokens and notification keys. Scheduled tasks are not
          in the file either, and workflows are files of the home repo, which git keeps.
        </Note>
      </Card>
      <Card title="Import">
        <div class="flex flex-col gap-3 p-4">
          <label class="flex flex-col gap-1">
            <span>Configuration file</span>
            <input
              type="file"
              accept="application/json,.json"
              aria-label="Configuration file"
              class="min-h-11 text-body desk:min-h-0"
              onChange={(event) => {
                const input = event.currentTarget;
                void readFile(input.files?.[0]).finally(() => {
                  input.value = "";
                });
              }}
            />
          </label>
          <Show when={refusal()}>
            {(why) => (
              <p role="alert" class="m-0 text-error">
                {why()} Nothing was changed.
              </p>
            )}
          </Show>
          <Show when={result()}>
            {(shown) => (
              <p
                role={shown().kind === "failed" ? "alert" : "status"}
                class={["m-0", shown().kind === "failed" ? "text-error" : "text-done"]}
              >
                {shown().text}
              </p>
            )}
          </Show>
        </div>
        <Show when={parsed()}>
          {(file) => (
            <div class="flex flex-col gap-3 border-t border-line p-4">
              <p class="m-0 text-muted">
                Exported{" "}
                {file().exportedAt === undefined
                  ? "at a date the file does not say"
                  : file().exportedAt}
                {file().appVersion === undefined ? "" : ` by Calin ${file().appVersion}`}. Nothing
                changes until you apply.
              </p>
              <Show when={file().interface}>
                {(layout) => (
                  <>
                    <Check
                      label="This browser's layout"
                      checked={applyLayout()}
                      onChange={setApplyLayout}
                    />
                    <ul class="m-0 list-disc pl-10 text-small text-muted desk:pl-9">
                      <For each={Object.entries(layout())}>
                        {([key, value]) => (
                          <li>
                            {LAYOUT_LABELS[key] ?? key}: {entriesOf(value)}{" "}
                            {entriesOf(value) === 1 ? "entry" : "entries"}
                          </li>
                        )}
                      </For>
                    </ul>
                    <span class="text-small text-muted">
                      Replaces these in this browser. Drafts, open tasks and places stay.
                    </span>
                  </>
                )}
              </Show>
              <Show when={file().server}>
                <Show
                  when={store.saved()}
                  fallback={<p class="m-0 text-muted">Reading this server's settings…</p>}
                >
                  <Show
                    when={changes().length > 0}
                    fallback={
                      <p class="m-0 text-muted">
                        The server's settings in the file are the ones this server has.
                      </p>
                    }
                  >
                    <Check
                      label="This server's settings"
                      checked={applyOthers()}
                      disabled={otherChanges().length === 0 || !store.canSave()}
                      onChange={setApplyOthers}
                    />
                    <Changes changes={otherChanges()} />
                    <Show when={pathChanges().length > 0}>
                      <Check
                        label="The paths on this machine"
                        checked={applyPaths()}
                        disabled={!store.canSave()}
                        onChange={setApplyPaths}
                      />
                      <span class="text-small text-muted">
                        Unchecked by default: the file does not say which machine it came from, and
                        a path on another machine means nothing here.
                      </span>
                      <Changes changes={pathChanges()} />
                    </Show>
                    <Show when={!store.canSave()}>
                      <NotPairedNote />
                    </Show>
                  </Show>
                </Show>
              </Show>
              <div class="flex flex-wrap items-center gap-3">
                <Button variant="primary" onClick={() => void apply()}>
                  Apply
                </Button>
                <Button onClick={() => setParsed(undefined)}>Cancel</Button>
              </div>
            </div>
          )}
        </Show>
      </Card>
    </Page>
  );
}

/** The settings that would change, each as `name: now → in the file`. */
function Changes(props: { changes: ReturnType<typeof diffSettings> }) {
  return (
    <ul class="m-0 flex list-none flex-col gap-2 p-0 text-small">
      <For each={props.changes}>
        {(change) => (
          <li class="flex flex-col gap-0.5 break-words">
            <span class="font-semibold">
              {change.label}
              {change.path ? " (a path on the machine that exported it)" : ""}
            </span>
            <span class="text-muted">
              {change.from} → <span class="text-text">{change.to}</span>
            </span>
          </li>
        )}
      </For>
    </ul>
  );
}
