// A pull request or an issue at full size over the page that opened it (a task), so the user
// reads and acts on it without leaving that page. It is the GitHub page's preview, in a dialog.
import { onSettled, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { FormFactorContext } from "../../app/formFactor";
import { FullSizeDialog } from "../../ui/FullSizeDialog";
import { PreviewBody } from "./Preview";
import { PreviewActions, PreviewTabs, PreviewTitle } from "./PreviewHeader";
import { createPreviewModel } from "./previewModel";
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
  const model = createPreviewModel({
    get list() {
      return props.list;
    },
    get param() {
      return props.param;
    },
    work,
  });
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
      title={<PreviewTitle model={model} />}
      onClose={props.onClose}
      tabs={<PreviewTabs model={model} class="border-b border-line" />}
      actions={
        <PreviewActions
          model={model}
          work={work}
          list={props.list}
          param={props.param}
          phone={!desk()}
          pageLink={props.pageLink !== false}
        />
      }
    >
      <PreviewBody model={model} list={props.list} work={work} phone={!desk()} />
    </FullSizeDialog>
  );
}
