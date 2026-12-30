import { Show } from "solid-js";
import { isNotPaired, PairLink } from "../../app/NotPaired";

/** What the server refused, with the way to pair when that is why. */
export function Problem(props: { text: string | undefined }) {
  return (
    <Show when={props.text}>
      {(text) => (
        <p role="alert" class="m-0 text-small whitespace-pre-line text-error">
          {text()}
          <Show when={isNotPaired(text())}>
            {" "}
            <PairLink />
          </Show>
        </p>
      )}
    </Show>
  );
}
