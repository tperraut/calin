import { Show, useContext } from "solid-js";
import { Icon } from "../ui/Icon";
import { Tooltip } from "../ui/Tooltip";
import { AppDataContext } from "./data";
import { memoryText, memoryTip } from "./memory";

/**
 * The status bar's memory item: an icon and `web 85.0 MB · server 142.0 MB`. It measures itself
 * against its container (the bar's right group): the labels go first (`85.0 · 142.0 MB`), then
 * the numbers, leaving the icon, whose tooltip keeps everything. Nothing is shown before the first
 * read.
 */
export function MemoryUse() {
  const { memory } = useContext(AppDataContext);
  const full = () => memoryText(memory.web(), memory.server(), false);
  const short = () => memoryText(memory.web(), memory.server(), true);
  const tip = () => memoryTip(memory.web(), memory.server());
  return (
    <Show when={full()}>
      {(text) => (
        <Tooltip text={tip()} placement="above">
          <span
            role="img"
            aria-label={tip()}
            data-memory=""
            class="inline-flex items-center gap-1 whitespace-nowrap"
          >
            <Icon name="memory" />
            <span class="hidden @min-[560px]:inline">{text()}</span>
            <span class="hidden @min-[470px]:@max-[559px]:inline">{short()}</span>
          </span>
        </Tooltip>
      )}
    </Show>
  );
}
