import { useNavigate } from "@solidjs/router";
import type { JSX } from "@solidjs/web";
import { Loading, onSettled, Show } from "solid-js";
import { AppDataContext, type AppData } from "./data";
import { DesktopLayout } from "./DesktopLayout";
import { createIsDesk, FormFactorContext } from "./formFactor";
import { keyAction } from "./keys";
import { PhoneLayout } from "./PhoneLayout";
import { useAddress } from "./useAddress";

function Keys(props: { data: AppData }) {
  const navigate = useNavigate();
  const address = useAddress();
  onSettled(() => {
    const onKey = (event: KeyboardEvent) => {
      const action = keyAction(event, address());
      if (action === undefined) return;
      event.preventDefault();
      if ("go" in action) navigate(action.go);
      else props.data.ui.togglePanel(action.toggle);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  });
  return null;
}

/**
 * The frame around every route: the app's data, the layout of this form factor (one each, same
 * routes and data), the keys. It starts reading the server once it is on screen.
 */
export function Shell(props: { data: AppData; children: JSX.Element }) {
  const form = createIsDesk();
  // A page whose code loads on demand waits here, inside the frame, not before the first paint.
  const page = () => (
    <Loading fallback={<p class="m-0 p-6 text-muted">Loading…</p>}>{props.children}</Loading>
  );
  onSettled(() => {
    const stop = props.data.start();
    return () => {
      stop();
      form.stop();
    };
  });
  return (
    <AppDataContext value={props.data}>
      <FormFactorContext value={{ desk: form.desk }}>
        <Keys data={props.data} />
        <Show when={form.desk()} fallback={<PhoneLayout>{page()}</PhoneLayout>}>
          <DesktopLayout>{page()}</DesktopLayout>
        </Show>
      </FormFactorContext>
    </AppDataContext>
  );
}
