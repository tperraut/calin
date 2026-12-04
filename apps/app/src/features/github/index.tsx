// The GitHub lot's screens: the left panel's GitHub section and the GitHub view. The router and
// the left panel import them from here; nothing else of this folder is imported outside it.
import { For, useContext } from "solid-js";
import { GITHUB_LABEL, GITHUB_LISTS, href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { useAddress } from "../../app/useAddress";
import { Placeholder } from "../../ui/Placeholder";
import { Row } from "../../ui/Row";
import { Section } from "../../ui/Section";

/** The left panel's GitHub section: My issues, Pull requests, Deployments (counts to come). */
export function GitHubSection() {
  const { ui } = useContext(AppDataContext);
  const address = useAddress();
  const current = () => {
    const here = address();
    return here.view === "github" ? here.list : undefined;
  };
  return (
    <Section title="GitHub" open={!ui.isFolded("github")} onToggle={() => ui.toggleFold("github")}>
      <For each={GITHUB_LISTS}>
        {(list) => (
          <Row href={href({ view: "github", list })} selected={current() === list}>
            {GITHUB_LABEL[list]}
          </Row>
        )}
      </For>
    </Section>
  );
}

/** `/github/:list`: issues, pull requests or deployments, with an optional preview. */
export function GitHubPage() {
  const address = useAddress();
  const title = () => {
    const here = address();
    if (here.view !== "github") return "GitHub";
    return here.preview === undefined
      ? `GitHub: ${GITHUB_LABEL[here.list]}`
      : `GitHub: ${GITHUB_LABEL[here.list]}, preview of ${here.preview}`;
  };
  return <Placeholder title={title()} lot="GitHub page" />;
}
