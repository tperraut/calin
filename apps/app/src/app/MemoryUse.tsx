import { Show, useContext } from "solid-js";
import { Icon } from "../ui/Icon";
import { Tooltip } from "../ui/Tooltip";
import { AppDataContext } from "./data";
import { MachineReadings } from "./MachineReadings";
import { cpuText, diskSpace, memorySpace, readingsOf, readingsText, spaceText } from "./memory";

/**
 * The status bar's use of the machine: the processor, the memory, then the disk. It measures
 * itself against its container (the bar's right group): the repeated units go first, then the
 * disk's sizes, the memory's, the memory's share with the disk, and last the processor, leaving the
 * memory's icon. The tooltip keeps everything.
 * Nothing is shown before the first read.
 */
export function MemoryUse() {
  const { memory } = useContext(AppDataContext);
  return (
    <Show when={memory.use()}>
      {(use) => (
        <Tooltip
          text={
            <div class="w-72 p-2">
              <MachineReadings use={use()} />
            </div>
          }
          placement="above"
        >
          <span
            role="img"
            tabindex="0"
            aria-label={readingsText(readingsOf(use()))}
            data-memory=""
            class="inline-flex items-center gap-1 whitespace-nowrap"
          >
            <Show when={cpuText(use())}>
              {(cpu) => (
                <span class="hidden items-center gap-1 @min-[320px]:inline-flex">
                  <Icon name="cpu" />
                  <span>{cpu()}</span>
                  <span class="hidden @min-[520px]:inline">·</span>
                </span>
              )}
            </Show>
            <Icon name="memory" />
            <Show when={memorySpace(use())}>
              {(space) => (
                <>
                  <span class="hidden @min-[680px]:inline">{spaceText(space(), false)}</span>
                  <span class="hidden @min-[520px]:@max-[680px]:inline">
                    {spaceText(space(), true)}
                  </span>
                  <span class="hidden @min-[400px]:@max-[520px]:inline">{space().percent}%</span>
                </>
              )}
            </Show>
            <Show when={diskSpace(use())}>
              {(space) => (
                <span class="hidden items-center gap-1 @min-[400px]:inline-flex">
                  <span class="hidden @min-[520px]:inline">·</span>
                  <Icon name="disk" />
                  <span class="hidden @min-[680px]:inline">{spaceText(space(), false)}</span>
                  <span class="hidden @min-[630px]:@max-[680px]:inline">
                    {spaceText(space(), true)}
                  </span>
                  <span class="@min-[630px]:hidden">{space().percent}%</span>
                </span>
              )}
            </Show>
          </span>
        </Tooltip>
      )}
    </Show>
  );
}
