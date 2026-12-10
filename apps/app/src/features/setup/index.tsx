// Setting up Calin on this machine (`/setup`): home repo, repos, Doctor. The same content is the
// desk's centre when nothing is set up yet (`FirstRun`).
import { onSettled, Show, useContext } from "solid-js";
import { href } from "../../app/address";
import { AppDataContext } from "../../app/data";
import { Button } from "../../ui/Button";
import { Card, Field, Page } from "../../ui/Form";
import { AddReposStep } from "./AddReposStep";
import { useHomeStatus } from "./homeStatus";
import { HomeRepoStep } from "./HomeRepoStep";
import { doctorOf } from "../settings/doctor";
import { useMachine, type Machine } from "./machine";
import { RepoList } from "./RepoList";

export { needsSetup, useMachine } from "./machine";

/** The three steps: home repo, repos, Doctor. */
function Steps(props: { machine: Machine }) {
  const { api } = useContext(AppDataContext);
  // Doctor's own count, the one the Doctor page shows.
  const doctor = doctorOf(api);
  onSettled(() => void doctor.run());
  const warnings = () => doctor.warnings() ?? 0;
  const home = useHomeStatus();
  return (
    <Card>
      <Field label="1 · Home repo" hint="It keeps the list of repos, the agents and the rules.">
        <HomeRepoStep machine={props.machine} />
      </Field>
      <Field
        label="2 · Repos"
        hint="Calin lists the git repos of a folder. You tick the ones to add."
      >
        <AddReposStep machine={props.machine} home={home} />
      </Field>
      <Field label="3 · Doctor" hint="Checks git, the GitHub login and the coding tools.">
        <div class="flex flex-wrap items-center gap-2">
          <Button href={href({ view: "settings", page: "doctor" })}>Open Doctor</Button>
          <span class={warnings() > 0 ? "text-question" : "text-muted"}>
            {warnings() === 0
              ? "No warning"
              : `${warnings()} ${warnings() === 1 ? "warning" : "warnings"}`}
          </span>
        </div>
      </Field>
    </Card>
  );
}

/** Set up Calin on this machine: the steps, then the repos it knows, read-only. */
export function FirstRun(props: { machine: Machine }) {
  return (
    <Page
      title="Set up Calin on this machine"
      lead="Calin needs a home repo, the repos to work in, and a coding tool."
    >
      <Steps machine={props.machine} />
      <Show when={(props.machine.repos() ?? []).length > 0}>
        <RepoList machine={props.machine} />
      </Show>
    </Page>
  );
}

/** `/setup`. */
export function SetupPage() {
  // Read once here: a prop written as a call would build a new machine on every read.
  const machine = useMachine();
  return <FirstRun machine={machine} />;
}
