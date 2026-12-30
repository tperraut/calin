// The Settings lot's screens: the settings menu (the left panel on a desk, the page on a phone)
// and each settings page (`/settings/:page`).
import type { JSX } from "@solidjs/web";
import { createMemo, For, onSettled, Show, useContext } from "solid-js";
import { href, SETTINGS_LABEL, type SettingsPage as PageName } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { FormFactorContext } from "../../app/formFactor";
import { Account } from "../../app/SignIn";
import { useAddress } from "../../app/useAddress";
import { Icon } from "../../ui/Icon";
import { Row } from "../../ui/Row";
import { Section } from "../../ui/Section";
import { BrowserPage } from "../pairing";
import { AgentsPage } from "./AgentsPage";
import { AppearancePage } from "./AppearancePage";
import { BehaviourPage } from "./BehaviourPage";
import { ConnectorsPage } from "./ConnectorsPage";
import { doctorOf } from "./doctor";
import { DoctorPage } from "./DoctorPage";
import { ExportPage } from "./ExportPage";
import { NotificationsPage } from "./NotificationsPage";
import { ProjectsPage } from "./ProjectsPage";
import { useSaveKey } from "./saveKey";
import { ScheduledPage } from "./ScheduledPage";
import { ShortcutsPage } from "./ShortcutsPage";
import { UsagePage } from "./UsagePage";
import { WorktreesPage } from "./WorktreesPage";

/** The menu's groups, in the prototype's order. */
const GROUPS: readonly { id: string; title: string; pages: readonly PageName[] }[] = [
  {
    id: "work",
    title: "Work",
    pages: ["projects", "agents", "worktrees", "behaviour", "scheduled"],
  },
  { id: "machine", title: "This machine", pages: ["connectors", "doctor", "usage", "browser"] },
  {
    id: "interface",
    title: "Interface",
    pages: ["notifications", "appearance", "shortcuts", "export"],
  },
];

const PAGES: Readonly<Record<PageName, () => JSX.Element>> = {
  projects: ProjectsPage,
  agents: AgentsPage,
  worktrees: WorktreesPage,
  behaviour: BehaviourPage,
  scheduled: ScheduledPage,
  connectors: ConnectorsPage,
  doctor: DoctorPage,
  usage: UsagePage,
  browser: BrowserPage,
  notifications: NotificationsPage,
  appearance: AppearancePage,
  shortcuts: ShortcutsPage,
  export: ExportPage,
};

/** What a menu row says after its name: a count, or the warnings of Doctor. */
function Detail(props: { page: PageName }) {
  const { scheduled, api } = useContext(AppDataContext);
  const warnings = () => doctorOf(api).warnings();
  return (
    <>
      <Show when={props.page === "scheduled" && scheduled()}>
        {(count) => <span class="text-small text-muted">{count()}</span>}
      </Show>
      <Show when={props.page === "doctor" && (warnings() ?? 0) > 0}>
        <span class="text-small text-question">
          {warnings()} {warnings() === 1 ? "warning" : "warnings"}
        </span>
      </Show>
    </>
  );
}

/** The list of settings pages in three groups. */
export function SettingsMenu() {
  const address = useAddress();
  const { ui, api } = useContext(AppDataContext);
  const { desk } = useContext(FormFactorContext);
  const current = () => {
    const here = address();
    return here.view === "settings" ? here.page : undefined;
  };
  // Doctor's warnings show in its row even before its page is opened.
  onSettled(() => {
    void doctorOf(api).run();
  });
  return (
    <>
      <Show when={desk()}>
        <Row href={href({ view: "inbox" })} class="text-muted">
          ← Back to tasks
        </Row>
      </Show>
      <For each={GROUPS}>
        {(group) => (
          <Section
            title={group.title}
            open={!ui.isFolded(`settings-${group.id}`)}
            onToggle={() => ui.toggleFold(`settings-${group.id}`)}
          >
            <For each={group.pages}>
              {(page) => (
                <Row href={href({ view: "settings", page })} selected={current() === page}>
                  <span class="flex-1">{SETTINGS_LABEL[page]}</span>
                  <Detail page={page} />
                  <Show when={!desk()}>
                    <Icon name="folded" class="text-muted" />
                  </Show>
                </Row>
              )}
            </For>
          </Section>
        )}
      </For>
      <Account />
    </>
  );
}

/** `/settings` and `/settings/:page`. */
export function SettingsPage() {
  useSaveKey();
  const address = useAddress();
  const { desk } = useContext(FormFactorContext);
  // Memos, so that a page whose own query changes (Usage) is not drawn again from scratch.
  const page = createMemo(() => {
    const here = address();
    return here.view === "settings" ? here.page : undefined;
  });
  // On a desk the menu is the left panel, and `/settings` opens Behaviour.
  const shown = createMemo((): PageName => page() ?? "behaviour");
  return (
    <Show when={page() !== undefined || desk()} fallback={<SettingsMenu />}>
      {PAGES[shown()]()}
    </Show>
  );
}
