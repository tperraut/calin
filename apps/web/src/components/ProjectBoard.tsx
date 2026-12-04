import { createUniqueId, For, Show, useContext } from "solid-js";
import type { ProjectBoard as Board } from "@calin/client/gen/ProjectBoard";
import type { ProjectItem } from "@calin/client/gen/ProjectItem";
import type { ProjectView } from "@calin/client/gen/ProjectView";
import { createRequest } from "../lib/request";
import { workItemPath } from "../lib/work";
import { AppContext } from "../state/app";
import { LinkedSessionChips } from "./WorkRows";

// The home repo's GitHub project, grouped by its Status field (GitHub work
// spec, section 5). Shown only when the settings name a project.

/** Why the project cannot be read, with the command that would fix it. Calin never runs it. */
export function ProjectProblem(props: { view: ProjectView }) {
  return (
    <div
      role="status"
      class="flex flex-col gap-2 rounded-md bg-sunken p-3 text-sm"
      data-part="project-problem"
    >
      <p class="wrap-break-word">
        The project <span class="font-mono">{props.view.project}</span> cannot be read:{" "}
        {props.view.problem}
      </p>
      <Show when={props.view.command}>
        {(command) => (
          <p class="flex flex-col gap-1">
            <span>Run this on the server's machine, then come back:</span>
            <code class="w-fit rounded bg-surface px-2 py-1 font-mono text-xs select-all">
              {command()}
            </code>
          </p>
        )}
      </Show>
    </div>
  );
}

function ItemCard(props: { item: ProjectItem; board: Board; onMoved: () => void }) {
  const app = useContext(AppContext);
  const selectId = createUniqueId();
  const move = createRequest(async (statusId: string) => {
    await app.work.moveProjectItem(props.item.id, statusId);
    props.onMoved();
  });
  const href = () => {
    const item = props.item;
    return item.repo_id && item.kind && item.number
      ? workItemPath(item.repo_id, item.kind, item.number)
      : undefined;
  };
  return (
    <li
      class="flex flex-col gap-1.5 rounded-md border border-line bg-surface p-2"
      data-part="project-item"
    >
      <Show
        when={href()}
        fallback={<span class="text-sm font-medium wrap-break-word">{props.item.title}</span>}
      >
        {(path) => (
          <a href={path()} class="text-sm font-medium wrap-break-word hover:underline">
            <Show when={props.item.number}>
              {(number) => <span class="font-mono text-muted">#{number()} </span>}
            </Show>
            {props.item.title}
          </a>
        )}
      </Show>
      <LinkedSessionChips sessions={props.item.sessions} />
      <label for={selectId} class="sr-only">
        Status of {props.item.title}
      </label>
      <select
        id={selectId}
        class="field h-11 px-2 text-xs lg:h-8"
        value={props.item.status_id ?? ""}
        disabled={move.busy()}
        onChange={(event) => void move.run(event.currentTarget.value)}
      >
        <Show when={props.item.status_id === null}>
          <option value="">No status</option>
        </Show>
        <For each={props.board.statuses}>
          {(status) => <option value={status.id}>{status.name}</option>}
        </For>
      </select>
      <Show when={move.error()}>
        {(message) => (
          <p role="alert" class="text-xs text-tone-danger">
            {message()}
          </p>
        )}
      </Show>
    </li>
  );
}

/** One column per status, then the items without one. Columns sit side by side on a desk, stacked on a phone. */
export function ProjectColumns(props: { board: Board; onMoved: () => void }) {
  const columns = () => [
    ...props.board.statuses.map((status) => ({ id: status.id, name: status.name })),
    { id: "", name: "No status" },
  ];
  const itemsOf = (id: string) => props.board.items.filter((item) => (item.status_id ?? "") === id);
  return (
    <div class="flex flex-col gap-3 lg:flex-row lg:overflow-x-auto" data-part="project">
      <For each={columns().filter((column) => column.id !== "" || itemsOf("").length > 0)}>
        {(column) => (
          <section
            class="flex min-w-56 flex-col gap-2 rounded-md bg-sunken p-2 lg:w-64 lg:shrink-0"
            aria-label={column.name}
          >
            <h2 class="flex items-center justify-between text-sm font-semibold">
              {column.name}
              <span class="rounded-full bg-surface px-2 text-xs text-muted">
                {itemsOf(column.id).length}
              </span>
            </h2>
            <ul class="flex flex-col gap-2">
              <For each={itemsOf(column.id)} keyed={(item) => item.id}>
                {(item) => <ItemCard item={item()} board={props.board} onMoved={props.onMoved} />}
              </For>
            </ul>
          </section>
        )}
      </For>
    </div>
  );
}
