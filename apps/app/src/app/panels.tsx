import { useContext } from "solid-js";
import { Splitter } from "../ui/Splitter";
import { AppDataContext } from "./data";
import { PANEL_SIZE, type SizedPanel } from "./ui";

/** Biggest share of the window a side panel may take, so the centre always keeps room. */
const MAX_SHARE: Record<Exclude<SizedPanel, "composer">, string> = {
  left: "30vw",
  right: "40vw",
  preview: "60vw",
};

/** The width of a side panel: the one the user dragged, held under its share of the window. */
export function panelStyle(width: number, side: Exclude<SizedPanel, "composer">) {
  return { width: `${width}px`, "max-width": MAX_SHARE[side] };
}

const LABEL: Record<SizedPanel, string> = {
  left: "Left panel",
  right: "Right panel",
  preview: "Preview panel",
  composer: "Message box height",
};

/**
 * The divider on the inner edge of a resizable panel; dragging it resizes that panel. The message
 * box's is a horizontal one on its top edge: dragging up makes the text field taller.
 */
export function PanelSplitter(props: { side: SizedPanel }) {
  const { ui } = useContext(AppDataContext);
  const limits = PANEL_SIZE[props.side];
  return (
    <Splitter
      label={LABEL[props.side]}
      value={ui.panelSize(props.side)}
      min={limits.min}
      max={limits.max}
      // The left panel grows when its edge moves right; the right panels, when their edge moves left.
      grows={props.side === "left" ? 1 : -1}
      axis={props.side === "composer" ? "y" : "x"}
      onChange={(width) => ui.setPanelSize(props.side, width)}
      onReset={() => ui.setPanelSize(props.side, undefined)}
    />
  );
}
