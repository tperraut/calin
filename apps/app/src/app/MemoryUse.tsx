import { Show, useContext } from "solid-js";
import { Icon } from "../ui/Icon";
import { Tooltip } from "../ui/Tooltip";
import { AppDataContext } from "./data";
import { cpuText, memoryPercent, memoryText, memoryTip } from "./memory";

/**
 * The status bar's use of the machine: the processor, then the memory (`memoryText`). It measures
 * itself against its container (the bar's right group): the repeated units go first, then the
 * sizes, then the share of the memory in use, leaving its icon. The tooltip keeps everything.
 * Nothing is shown before the first read.
 */
export function MemoryUse() {
  const { memory } = useContext(AppDataContext);
  return (
    <Show when={memory.use()}>
      {(use) => (
        <Tooltip text={memoryTip(use())} placement="above">
          <span
            role="img"
            aria-label={memoryTip(use())}
            data-memory=""
            class="inline-flex items-center gap-1 whitespace-nowrap"
          >
            <Show when={cpuText(use())}>
              {(cpu) => (
                <>
                  <Icon name="cpu" />
                  <span>{cpu()}</span>
                  <span>·</span>
                </>
              )}
            </Show>
            <Icon name="memory" />
            <span class="hidden @min-[540px]:inline">{memoryText(use(), false)}</span>
            <span class="hidden @min-[490px]:@max-[539px]:inline">{memoryText(use(), true)}</span>
            <span class="hidden @min-[380px]:@max-[489px]:inline">{memoryPercent(use())}</span>
          </span>
        </Tooltip>
      )}
    </Show>
  );
}
