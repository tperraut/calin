import { useNavigate } from "@solidjs/router";
import type { Attachment } from "@calin/client/gen/Attachment";
import type { IssueDetail } from "@calin/client/gen/IssueDetail";
import type { PermissionMode } from "@calin/client/gen/PermissionMode";
import type { Repo } from "@calin/client/gen/Repo";
import type { Effort } from "@calin/client/gen/Effort";
import type { JSX } from "@solidjs/web";
import { createEffect, createMemo, createSignal, For, Show, useContext } from "solid-js";
import { href, taskHref } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { createDraft } from "../../app/drafts";
import { messageOf } from "../../app/errors";
import { SEND_KEYS } from "../../app/keys";
import { useAddress } from "../../app/useAddress";
import {
  ADVISOR_CHOICES,
  EFFORTS,
  LIMIT_BEHAVIOURS,
  PERMISSIONS,
  runnerLabel,
} from "../../model/choices";
import { ADVISOR_HELP, useAdvisorProblem } from "../flow/Advisor";
import { Button } from "../../ui/Button";
import { Failure } from "../../ui/Failure";
import { Card, Choice, Field, Page } from "../../ui/Form";
import { IconButton } from "../../ui/IconButton";
import { StateChip } from "../github/Chips";
import { realRunners, useMachine, workRepos } from "../setup/machine";
import {
  issueLinksIn,
  linkKey,
  MAX_LINKED_ISSUES,
  repoOfLink,
  sameLinks,
  type IssueLink,
} from "./issueLink";
import {
  firstPlanner,
  firstRole,
  plannerSummary,
  startRequest,
  withRunner,
  type Planner,
} from "./planner";

/** The sentinel of a choice that leaves the tool's own default. */
const DEFAULT = "";

/** What one read of an issue came to. */
type IssueRead =
  | { state: "reading" }
  | { state: "found"; detail: IssueDetail; repo: Repo }
  | { state: "failed"; reason: string };

/** What the page shows of one linked issue: its read, or that its repo is not registered. */
type IssueView = IssueRead | { state: "unregistered"; reason: string };

const kilobytes = (bytes: number): string =>
  bytes < 1024 * 1024
    ? `${Math.max(1, Math.round(bytes / 1024))} kB`
    : `${(bytes / 1024 / 1024).toFixed(1)} MB`;

/** One line of the agent field: its step and name, then its buttons. */
function Step(props: { name: string; children: JSX.Element }) {
  return (
    <div class="flex flex-col gap-2 desk:flex-row desk:items-center desk:gap-4">
      <span class="text-muted desk:w-18 desk:flex-none">{props.name}</span>
      {props.children}
    </div>
  );
}

/** One linked issue: its repo, title and state, or why it could not be read. */
function LinkedIssue(props: { label: string; number: number; view: IssueView }) {
  return (
    <li class="m-0 flex list-none flex-col gap-1 p-0">
      <div class="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-box bg-window px-3 py-2">
        <Show
          when={props.view.state === "found" ? props.view : undefined}
          fallback={
            <>
              <span class="font-code text-mono break-all text-muted">{props.label}</span>
              <span class="min-w-0 flex-1 break-words text-muted">
                {props.view.state === "failed"
                  ? `Could not read: ${props.view.reason}`
                  : props.view.state === "unregistered"
                    ? "Not read"
                    : "Reading the issue…"}
              </span>
              <span class="text-muted">#{props.number}</span>
            </>
          }
        >
          {(found) => (
            <>
              <span class="font-code text-mono text-muted">{found().repo.name}</span>
              <span class="min-w-0 flex-1 break-words">{found().detail.issue.title}</span>
              <StateChip state={found().detail.issue.state} />
              <span class="text-muted">#{props.number}</span>
            </>
          )}
        </Show>
      </div>
      <Show when={props.view.state === "unregistered" ? props.view : undefined}>
        {(unregistered) => <span class="text-small text-muted">{unregistered().reason}</span>}
      </Show>
    </li>
  );
}

/**
 * `/new`: one box for what should be done, the first agent's role (the planner unless changed),
 * its tool, model and effort, and a Start button. An issue is linked only when its link is in
 * the text. The agent picks the repos. `?text=` fills the box and never starts anything.
 */
export function NewTaskPage() {
  const { api, health } = useContext(AppDataContext);
  const navigate = useNavigate();
  const address = useAddress();
  const machine = useMachine();
  const draft = createDraft(() => "new");
  const text = draft.text;
  const setText = draft.set;
  const [chosen, setChosen] = createSignal<Planner | undefined>();
  const [pickedRole, setPickedRole] = createSignal<string | undefined>();
  const [permission, setPermission] = createSignal<PermissionMode | undefined>();
  const [atLimit, setAtLimit] = createSignal<"continue" | "wait">("continue");
  const [advisor, setAdvisor] = createSignal<"off" | "main">("off");
  const advisorProblem = useAdvisorProblem();
  const [files, setFiles] = createSignal<readonly Attachment[]>([]);
  const [uploading, setUploading] = createSignal(0);
  const [dragging, setDragging] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const [failure, setFailure] = createSignal<string | undefined>();
  let picker: HTMLInputElement | undefined;

  // `?text=` (an issue's "Start a task") fills the box; the user decides when to start.
  createEffect(
    () => {
      const here = address();
      return here.view === "new" ? here.text : undefined;
    },
    (filled) => {
      if (filled !== undefined) setText(filled);
    },
  );

  const tools = () => realRunners(machine.runners() ?? [], health());
  const roles = () => machine.settings()?.roles ?? [];
  // Until the user picks, the role is the planner, when the settings have that role.
  const roleName = () => pickedRole() ?? firstRole(machine.settings());
  const role = () => roles().find((one) => one.name === roleName());
  // Until the user picks, the agent is the role's and the settings' choice; read where it is shown.
  const planner = (): Planner => chosen() ?? firstPlanner(tools(), machine.settings(), role());
  const runner = () => tools().find((one) => one.id === planner().runner);
  const mode = (): PermissionMode =>
    permission() ?? machine.settings()?.default_permission_mode ?? "autonomous";

  // The issues the text links, each found among the registered repos, then read from the server.
  // The same list while the text names the same issues, and each read is kept under its link: a
  // keystroke that leaves a link alone reads nothing again, and a new link reads only itself.
  const linked = createMemo<{ links: IssueLink[]; more: number }>((previous) => {
    const next = issueLinksIn(text());
    return previous !== undefined &&
      previous.more === next.more &&
      sameLinks(previous.links, next.links)
      ? previous
      : next;
  });
  const [reads, setReads] = createSignal<Readonly<Record<string, IssueRead>>>({});
  const asked = new Set<string>();
  const remember = (key: string, read: IssueRead) =>
    setReads((known) => ({ ...known, [key]: read }));
  createEffect(
    () => ({ links: linked().links, repos: machine.repos(), known: reads() }),
    ({ links, repos, known }) => {
      if (repos === undefined) return;
      for (const found of links) {
        const repo = repoOfLink(repos, found);
        const key = linkKey(found);
        if (repo === undefined || asked.has(key)) continue;
        asked.add(key);
        remember(key, { state: "reading" });
        api.getIssue(repo.id, found.number).then(
          (detail) => remember(key, { state: "found", detail, repo }),
          (error: unknown) => remember(key, { state: "failed", reason: messageOf(error) }),
        );
      }
      // A failed read is tried again when its link comes back after leaving the text.
      const here = new Set(links.map(linkKey));
      for (const [key, read] of Object.entries(known)) {
        if (read.state === "failed" && !here.has(key)) {
          asked.delete(key);
          setReads(({ [key]: _gone, ...rest }) => rest);
        }
      }
    },
  );
  const viewOf = (found: IssueLink): IssueView => {
    const repos = machine.repos();
    if (repos === undefined) return { state: "reading" };
    if (repoOfLink(repos, found) === undefined)
      return {
        state: "unregistered",
        reason: `${found.owner}/${found.repo} is not among your repos, so Calin cannot read it. The agent still gets your text, link included.`,
      };
    return reads()[linkKey(found)] ?? { state: "reading" };
  };
  const views = createMemo(() => linked().links.map((found) => ({ found, view: viewOf(found) })));

  const upload = async (list: FileList | readonly File[] | null | undefined): Promise<void> => {
    for (const file of Array.from(list ?? [])) {
      setUploading((count) => count + 1);
      try {
        const staged = await api.uploadAttachment(file.name, file);
        setFiles((known) => [...known, staged]);
      } catch (error) {
        setFailure(`Could not attach “${file.name}”: ${messageOf(error)}`);
      } finally {
        setUploading((count) => count - 1);
      }
    }
  };
  const forget = (file: Attachment) => {
    setFiles((known) => known.filter((one) => one.id !== file.id));
    api.forgetAttachment(file.id).catch(() => undefined);
  };

  const ready = () =>
    text().trim() !== "" &&
    uploading() === 0 &&
    views().every(({ view }) => view.state !== "reading");
  const start = async (): Promise<void> => {
    if (!ready() || busy()) return;
    setBusy(true);
    setFailure(undefined);
    try {
      const detail = await api.createSession(
        startRequest({
          text: text(),
          planner: planner(),
          role: roleName(),
          permission: permission(),
          issues: views().flatMap(({ view }) =>
            view.state === "found"
              ? [{ repo_id: view.repo.id, number: view.detail.issue.number }]
              : [],
          ),
          attachments: files().map((file) => file.id),
          autoResume: atLimit() === "continue",
          advisor: advisor() === "main",
        }),
      );
      draft.clear();
      navigate(taskHref(detail.session.id));
    } catch (error) {
      setFailure(`Could not start the task: ${messageOf(error)}`);
    } finally {
      setBusy(false);
    }
  };

  const modelOptions = () => [
    { value: DEFAULT, label: "Default" },
    ...(runner()?.models ?? []).map((model) => ({ value: model.id, label: model.label })),
  ];
  const effortOptions = () => [{ value: DEFAULT, label: "Default" }, ...EFFORTS];
  const pick = (next: Partial<Planner>) => setChosen((now) => ({ ...(now ?? planner()), ...next }));

  return (
    <Page title="New task">
      <div
        class={[
          "flex flex-col gap-3 rounded-box border bg-card px-4 py-3 focus-within:border-accent",
          dragging() ? "border-accent" : "border-line",
        ]}
        onDragOver={(event) => {
          event.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={(event) => {
          event.preventDefault();
          setDragging(false);
          void upload(event.dataTransfer?.files);
        }}
      >
        <textarea
          aria-label="What should be done"
          rows={4}
          placeholder="Describe the work. Paste the link of a GitHub issue to link it."
          class="w-full resize-none bg-transparent text-text outline-none placeholder:text-muted"
          value={text()}
          ref={(element) => {
            // A keyboard is there on a desk; a phone would raise its own at once.
            if (window.matchMedia("(min-width: 1024px)").matches) element.focus();
          }}
          onInput={(event) => setText(event.currentTarget.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) void start();
          }}
          onPaste={(event) => {
            const pasted = event.clipboardData?.files;
            if (pasted !== undefined && pasted.length > 0) void upload(pasted);
          }}
        />
        <div class="flex flex-wrap items-center gap-2">
          <IconButton
            icon="attach"
            variant="large"
            label="Attach a file"
            onClick={() => picker?.click()}
          />
          <input
            ref={(element) => (picker = element)}
            type="file"
            multiple
            hidden
            aria-label="Choose files to attach"
            onChange={(event) => {
              void upload(event.currentTarget.files);
              event.currentTarget.value = "";
            }}
          />
          <span class="hidden text-muted desk:inline">Drop files or images here</span>
        </div>
        <Show when={files().length > 0 || uploading() > 0}>
          <ul class="m-0 flex list-none flex-wrap gap-2 p-0" aria-label="Attached files">
            <For each={files()}>
              {(file) => (
                <li class="flex items-center gap-1 rounded-box border border-line bg-window py-1 pr-1 pl-3">
                  <span class="min-w-0 break-all">{file.name}</span>
                  <span class="text-small text-muted">{kilobytes(file.size)}</span>
                  <IconButton
                    icon="close"
                    label={`Remove ${file.name}`}
                    onClick={() => forget(file)}
                  />
                </li>
              )}
            </For>
            <Show when={uploading() > 0}>
              <li class="py-1 text-muted">
                Sending {uploading()} {uploading() === 1 ? "file" : "files"}…
              </li>
            </Show>
          </ul>
        </Show>
      </div>

      <Card>
        <Show when={views().length > 0}>
          <Field
            label={views().length === 1 ? "Linked issue" : "Linked issues"}
            hint={
              views().length === 1
                ? "Found in your text. Its title and description go to the agent, with its link."
                : "Found in your text, in this order. Each one's title and description go to the agent, with its link."
            }
          >
            <ul class="m-0 flex list-none flex-col gap-2 p-0" aria-label="Linked issues">
              <For each={views()}>
                {(one) => (
                  <LinkedIssue
                    label={`${one.found.owner}/${one.found.repo}`}
                    number={one.found.number}
                    view={one.view}
                  />
                )}
              </For>
            </ul>
            <Show when={linked().more > 0}>
              <span class="text-small text-muted">
                and {linked().more} more not sent: a task starts from at most {MAX_LINKED_ISSUES}{" "}
                issues. The agent still gets your text, links included.
              </span>
            </Show>
          </Field>
        </Show>
        <Show when={roles().length > 0}>
          <Field
            label="Role"
            hint="What the task's first agent is told to be. The planner gives out the work to other agents; another role does the work itself. Roles are set in Settings."
          >
            <Choice
              label="Role"
              value={roleName() ?? DEFAULT}
              options={roles().map((one) => ({ value: one.name, label: one.name }))}
              onChange={(name) => {
                setPickedRole(name);
                // Another role has its own tool, model and effort to start from.
                setChosen(undefined);
              }}
            />
          </Field>
        </Show>
        <Field label="Agent" hint="Choose its tool first, then its model and effort.">
          <Show
            when={tools().length > 0 || machine.runners() === undefined || health() === undefined}
            fallback={
              <p class="m-0 text-muted">
                Calin found no coding tool on this machine. Install Claude Code or Codex, then check{" "}
                <a href={href({ view: "setup" })}>Set up</a>.
              </p>
            }
          >
            <div class="flex flex-col gap-3">
              <Step name="1 · Tool">
                <Choice
                  label="Tool"
                  value={planner().runner}
                  options={tools().map((one) => ({ value: one.id, label: runnerLabel(one.id) }))}
                  onChange={(id) => setChosen(withRunner(tools(), machine.settings(), id, role()))}
                />
              </Step>
              <Step name="2 · Model">
                <Choice
                  label="Model"
                  value={planner().model ?? DEFAULT}
                  options={modelOptions()}
                  onChange={(model) => pick({ model: model === DEFAULT ? undefined : model })}
                />
              </Step>
              <Step name="3 · Effort">
                <Choice
                  label="Effort"
                  value={planner().effort ?? DEFAULT}
                  options={effortOptions()}
                  onChange={(effort) =>
                    pick({ effort: effort === DEFAULT ? undefined : (effort as Effort) })
                  }
                />
              </Step>
              <p class="m-0 text-muted">
                The {roleName() ?? "agent"} will run on{" "}
                <span class="text-text">{plannerSummary(planner(), tools())}</span>. The models
                listed are those of the tool you chose.
              </p>
            </div>
          </Show>
          <Failure message={machine.problem()} />
        </Field>
        <Field label="Permissions" hint="Default set in Settings, Behaviour.">
          <Choice
            label="Permissions"
            value={mode()}
            options={PERMISSIONS}
            onChange={setPermission}
          />
          <span class="text-small text-muted">
            {PERMISSIONS.find((one) => one.value === mode())?.hint}
          </span>
        </Field>
        <Field
          label="When the usage limit is reached"
          hint="For this task; you can change it later."
        >
          <Choice
            label="When the usage limit is reached"
            value={atLimit()}
            options={LIMIT_BEHAVIOURS}
            onChange={setAtLimit}
          />
          <span class="text-small text-muted">
            {LIMIT_BEHAVIOURS.find((one) => one.value === atLimit())?.hint}
          </span>
        </Field>
        <Field label="Advisor" hint="For this task; you can change it later.">
          <Choice
            label="Advisor"
            value={advisor()}
            options={ADVISOR_CHOICES.map((one) => ({
              ...one,
              disabled: one.on && advisorProblem() !== undefined,
            }))}
            onChange={setAdvisor}
          />
          <span class="text-small text-muted">{ADVISOR_HELP}</span>
          <Show when={advisorProblem()}>
            {(why) => <span class="text-small text-error">Unavailable: {why()}.</span>}
          </Show>
        </Field>
      </Card>

      <Show when={machine.repos() !== undefined && workRepos(machine.repos() ?? []).length === 0}>
        <p class="m-0 text-small text-muted">
          No repo is set up yet, so the agent works in an empty folder.{" "}
          <a href={href({ view: "setup" })}>Add repos in Set up</a>.
        </p>
      </Show>
      <Failure message={failure()} />
      <div class="flex flex-wrap items-center justify-end gap-2">
        <Button href={href({ view: "inbox" })} class="hidden desk:inline-flex">
          Cancel
        </Button>
        <span class="hidden text-small text-muted desk:inline">{SEND_KEYS}</span>
        <Button
          variant="primary"
          class="w-full desk:w-auto"
          disabled={!ready() || busy()}
          onClick={() => void start()}
        >
          {busy() ? "Starting…" : "Start task"}
        </Button>
      </div>
    </Page>
  );
}
