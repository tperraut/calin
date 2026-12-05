import { Show } from "solid-js";
import { isNotPaired, PairLink } from "../app/NotPaired";

/**
 * Why something failed, in one line under the control that failed; nothing when it did not. The
 * refusal of a browser that is not paired links to how to pair it.
 */
export function Failure(props: { message: string | undefined }) {
  return (
    <Show when={props.message}>
      {(text) => (
        <p role="alert" class="m-0 text-small text-error">
          {text()}
          <Show when={isNotPaired(text())}>
            {" "}
            <PairLink />.
          </Show>
        </p>
      )}
    </Show>
  );
}
