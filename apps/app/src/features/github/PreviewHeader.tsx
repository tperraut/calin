// The parts of the preview's header, shared by the drawer (`Preview`) and the full-size dialog
// (`WorkDialog`): what is open, then the pull request's actions and the links out. Each draws into
// the wrapping row its caller owns.
import { href } from "../../app/address";
import { Show } from "solid-js";
import { Chip } from "../../ui/Chip";
import { IconButton } from "../../ui/IconButton";
import { RepoName, StateChip } from "./Chips";
import { PullRequestActions } from "./PullRequestActions";
import type { PreviewModel } from "./previewModel";
import type { WorkStore } from "./work";

/** The title and number of what is open, with its state and repo. */
export function PreviewTitle(props: { model: PreviewModel }) {
  return (
    <Show when={props.model.header()} fallback={<div class="font-semibold">Preview</div>}>
      {(one) => (
        <>
          <div class="font-semibold break-words">
            {one().title} <span class="font-normal text-muted">#{one().number}</span>
          </div>
          <div class="mt-2 flex flex-wrap items-center gap-2 font-normal">
            <StateChip state={one().state} />
            <Chip>
              <RepoName name={one().repo} />
            </Chip>
          </div>
        </>
      )}
    </Show>
  );
}

/** Mark ready or merge, once the pull request is read: items of the wrapping row around them. */
export function PullActions(props: { model: PreviewModel; work: WorkStore; phone: boolean }) {
  return (
    <Show when={props.model.pull()}>
      {(detail) => (
        <PullRequestActions
          detail={detail()}
          work={props.work}
          phone={props.phone}
          reload={() => props.model.load()}
        />
      )}
    </Show>
  );
}

/**
 * The pull request's actions, then the icon buttons to GitHub (and, when `pageLink`, to the item
 * in the GitHub page). The close cross comes after them, from the caller.
 */
export function PreviewActions(props: {
  model: PreviewModel;
  work: WorkStore;
  list: "issues" | "pulls";
  param: string;
  phone: boolean;
  pageLink?: boolean;
}) {
  return (
    <>
      {/* A phone keeps its header short: the actions lead the body instead (`PreviewBody`). */}
      <Show when={!props.phone}>
        <PullActions model={props.model} work={props.work} phone={false} />
      </Show>
      <Show when={props.model.header()?.url}>
        {(url) => <IconButton icon="githubMark" label="Open on GitHub" href={url()} external />}
      </Show>
      <Show when={props.pageLink === true}>
        <IconButton
          icon="openInPage"
          label="Open in the GitHub page"
          href={href({ view: "github", list: props.list, preview: props.param })}
        />
      </Show>
    </>
  );
}
