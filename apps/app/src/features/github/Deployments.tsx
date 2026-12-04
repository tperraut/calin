import { DEPLOYMENTS_UNAVAILABLE } from "../../model/deployments";

/**
 * The Deployments list. The server has no deployment model yet (`model/deployments.ts`), so this
 * says what will be here and shows no row.
 */
export function Deployments() {
  return (
    <div class="flex flex-col gap-3">
      <section class="flex flex-col gap-3 rounded-box border border-line bg-card px-4 py-4">
        <h2 class="m-0 text-title font-semibold">{DEPLOYMENTS_UNAVAILABLE}</h2>
        <p class="m-0 text-muted">This list will show:</p>
        <ul class="m-0 flex list-disc flex-col gap-2 pl-5">
          <li>
            The deployments of a task, in order: which one comes first, which pull request it waits
            for, and which one is live.
          </li>
          <li>The last merges, with their branches, and where each one is deployed.</li>
        </ul>
        <p class="m-0 text-muted">
          Calin does not know when a deployment starts or when it is live. Until it does, the
          Deployed column of the pull requests and the Deploy steps of Ship say so too.
        </p>
      </section>
    </div>
  );
}
