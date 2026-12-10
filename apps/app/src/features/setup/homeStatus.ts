// Whether the home repo's `.calin/repos.yaml` has uncommitted changes: shared by what writes it
// on one screen (adding repos, editing a repo's commands, accepting a proposal) and the Commit
// bar that commits it.
import type { HomeStatus } from "@calin/client/gen/HomeStatus";
import { createSignal, onSettled, useContext, type Accessor } from "solid-js";
import { AppDataContext } from "../../app/data";

export type HomeStatusState = {
  status: Accessor<HomeStatus | undefined>;
  set: (status: HomeStatus) => void;
};

/** The status, read once when the screen shows. */
export function useHomeStatus(): HomeStatusState {
  const { api } = useContext(AppDataContext);
  const [status, setStatus] = createSignal<HomeStatus | undefined>();
  onSettled(() => {
    api.homeStatus().then(setStatus, () => undefined);
  });
  return { status, set: (next) => setStatus(next) };
}
