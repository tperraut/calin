// The Settings lot's screens: the settings menu (the left panel on a desk, the page on a phone)
// and each settings page (`/settings/:page`).
import { For, Show, useContext } from "solid-js";
import { href, SETTINGS_LABEL, SETTINGS_PAGES } from "../../app/address";
import { FormFactorContext } from "../../app/formFactor";
import { useAddress } from "../../app/useAddress";
import { Placeholder } from "../../ui/Placeholder";
import { Row } from "../../ui/Row";
import { Section } from "../../ui/Section";

/** The list of settings pages; the Settings lot groups it (Work, This machine, Interface). */
export function SettingsMenu() {
  const address = useAddress();
  const current = () => {
    const here = address();
    return here.view === "settings" ? here.page : undefined;
  };
  return (
    <Section title="Settings">
      <For each={SETTINGS_PAGES}>
        {(page) => (
          <Row href={href({ view: "settings", page })} selected={current() === page}>
            {SETTINGS_LABEL[page]}
          </Row>
        )}
      </For>
    </Section>
  );
}

/** `/settings` and `/settings/:page`. */
export function SettingsPage() {
  const address = useAddress();
  const { desk } = useContext(FormFactorContext);
  const page = () => {
    const here = address();
    return here.view === "settings" ? here.page : undefined;
  };
  return (
    <Show
      when={page()}
      fallback={
        <>
          {/* On a phone the menu is the page; on a desk it is the left panel. */}
          <Show when={!desk()}>
            <SettingsMenu />
          </Show>
          <Placeholder title="Settings" lot="Settings" />
        </>
      }
    >
      {(shown) => <Placeholder title={`Settings: ${SETTINGS_LABEL[shown()]}`} lot="Settings" />}
    </Show>
  );
}
