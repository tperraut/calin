// A pull request or an issue at full size over the page that opened it (a task), so the user
// reads and acts on it without leaving that page. It is the GitHub page's preview, in a dialog.
import { Show, onSettled, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { FormFactorContext } from "../../app/formFactor";
import { Button } from "../../ui/Button";
import { FullSizeDialog } from "../../ui/FullSizeDialog";
import { Preview } from "./Preview";
import { workStoreOf } from "./work";

const WORDS = { pulls: "Pull request", issues: "Issue" } as const;

export function WorkDialog(props: {
  list: "issues" | "pulls";
  /** `<owner>/<repo>/<number>`, as the GitHub page's `preview`. */
  param: string;
  onClose: () => void;
  /** Offers "Open in the GitHub page"; off on that page itself, where the user already is. */
  pageLink?: boolean;
}) {
  const { api } = useContext(AppDataContext);
  const { desk } = useContext(FormFactorContext);
  const work = workStoreOf(api);
  // The preview finds its repo in the lists. The desk's left panel keeps them read; a phone has
  // no such panel, so they are read here when nobody has yet.
  onSettled(() => {
    const read = props.list === "pulls" ? work.pulls() : work.issues();
    if (read === undefined) void work.refresh();
  });
  return (
    <FullSizeDialog
      open
      label={WORDS[props.list]}
      title={WORDS[props.list]}
      onClose={props.onClose}
      actions={
        <Show when={props.pageLink !== false}>
          <Button href={href({ view: "github", list: props.list, preview: props.param })}>
            Open in the GitHub page
          </Button>
        </Show>
      }
    >
      <Preview list={props.list} param={props.param} work={work} phone={!desk()} embedded />
    </FullSizeDialog>
  );
}
