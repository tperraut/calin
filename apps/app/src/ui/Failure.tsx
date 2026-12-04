import { Show } from "solid-js";

/** Why something failed, in one line under the control that failed; nothing when it did not. */
export function Failure(props: { message: string | undefined }) {
  return (
    <Show when={props.message}>
      {(text) => (
        <p role="alert" class="m-0 text-small text-error">
          {text()}
        </p>
      )}
    </Show>
  );
}
