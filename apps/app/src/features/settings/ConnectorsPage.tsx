// Settings, Connectors. The redesign has not designed connectors (docs/design/redesign/README.md,
// "Not designed yet") and the server has none, so this page says so and shows no rows.
import { Card, Page } from "../../ui/Form";
import { Note } from "./controls";

/** `/settings/connectors`. */
export function ConnectorsPage() {
  return (
    <Page
      title="Connectors"
      lead="What agents can reach outside the repos, and what they may do with it."
    >
      <Card>
        <Note>
          Not available yet. Calin has no connectors to list or connect. The GitHub login is checked
          in Doctor.
        </Note>
      </Card>
    </Page>
  );
}
