import { useContext } from "solid-js";
import { Splitter } from "../ui/Splitter";
import { AppDataContext } from "./data";
import { PANEL_WIDTH, type PanelSide } from "./ui";

/** Biggest share of the window a side panel may take, so the centre always keeps room. */
const MAX_SHARE: Record<PanelSide, string> = { left: "30vw", right: "40vw" };

/** The width of a side panel: the one the user dragged, held under its share of the window. */
export function panelStyle(width: number, side: PanelSide) {
  return { width: `${width}px`, "max-width": MAX_SHARE[side] };
}

const LABEL: Record<PanelSide, string> = { left: "Left panel", right: "Right panel" };

/** The divider on the inner edge of a side panel; dragging it resizes that panel. */
export function PanelSplitter(props: { side: PanelSide }) {
  const { ui } = useContext(AppDataContext);
  const limits = PANEL_WIDTH[props.side];
  return (
    <Splitter
      label={LABEL[props.side]}
      value={ui.panelWidth(props.side)}
      min={limits.min}
      max={limits.max}
      // The left panel grows when its edge moves right; the right panel, when its edge moves left.
      grows={props.side === "left" ? 1 : -1}
      onChange={(width) => ui.setPanelWidth(props.side, width)}
      onReset={() => ui.setPanelWidth(props.side, undefined)}
    />
  );
}
