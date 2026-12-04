// Settings, Shortcuts: the table the key handler reads (`SHORTCUTS` in app/keys.ts), so what this
// page lists is what the keys do.
import { SHORTCUTS, keysOf } from "../../app/keys";
import { Page } from "../../ui/Form";
import { Note, Table } from "./controls";

/** `/settings/shortcuts`. */
export function ShortcutsPage() {
  return (
    <Page
      title="Shortcuts"
      lead="Alt on Linux and Windows, Option on a Mac. A shortcut is matched by the physical key, so it works on every keyboard layout."
    >
      <Table
        label="Shortcuts"
        columns={[
          { head: "Action", width: "minmax(0,1fr)" },
          { head: "Keys", width: "200px" },
        ]}
        rows={SHORTCUTS}
        cells={(shortcut) => [
          <span>
            {shortcut.action}
            {shortcut.where === undefined ? "" : ` (${shortcut.where.toLowerCase()})`}
          </span>,
          <span class="font-code text-mono">{keysOf(shortcut)}</span>,
        ]}
      />
      <Note>
        Keys with Ctrl or Alt work while you type in a field; a key without one never does. Changing
        a key is not available yet.
      </Note>
    </Page>
  );
}
