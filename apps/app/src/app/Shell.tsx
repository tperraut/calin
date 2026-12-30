import { useNavigate } from "@solidjs/router";
import type { JSX } from "@solidjs/web";
import { createEffect, Loading, Match, onSettled, Show, Switch } from "solid-js";
import favicon from "../../public/favicon.svg?raw";
import { PairScreen } from "../features/pairing";
import { createTaskChanges, TaskChangesContext } from "../features/changes/useTaskChanges";
import { UpdateDialog, UpdateLock } from "../features/update";
import { countTasks } from "../model/task";
import { Toasts } from "../ui/Toasts";
import { AppDataContext, type AppData } from "./data";
import { DesktopLayout } from "./DesktopLayout";
import { createIsDesk, FormFactorContext } from "./formFactor";
import { keyAction } from "./keys";
import { PhoneLayout } from "./PhoneLayout";
import { SignInScreen } from "./SignIn";
import { useAddress } from "./useAddress";

const badgedIcon = favicon.replace(
  "</svg>",
  '<circle cx="26" cy="26" r="5" fill="#ffda38" stroke="#161b22" stroke-width="2" paint-order="stroke"/></svg>',
);

function Keys(props: { data: AppData }) {
  const navigate = useNavigate();
  const address = useAddress();
  onSettled(() => {
    const onKey = (event: KeyboardEvent) => {
      const action = keyAction(event, address(), props.data.ui.shortcuts());
      if (action === undefined) return;
      event.preventDefault();
      if (event.repeat) return;
      if ("go" in action) navigate(action.go);
      else props.data.ui.togglePanel(action.toggle);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  });
  return null;
}

/** An artifact's own page: of the server's news, it follows only an update of Calin. */
function ArtifactFrame(props: { data: AppData; children: JSX.Element }) {
  onSettled(() => props.data.updates.start());
  return <>{props.children}</>;
}

/** The layout of this form factor, reading the server while it is on screen. */
function Frame(props: { data: AppData; desk: () => boolean; children: JSX.Element }) {
  const changes = createTaskChanges();
  // A page whose code loads on demand waits here, inside the frame, not before the first paint.
  const page = () => (
    <Loading fallback={<p class="m-0 p-6 text-muted">Loading…</p>}>{props.children}</Loading>
  );
  onSettled(() => props.data.start());
  createEffect(
    () => countTasks(props.data.sessions.list()).needYou > 0,
    (needed) => {
      if (!needed) return;
      const icon = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
      const plain = icon?.getAttribute("href");
      if (!icon || !plain) return;
      icon.href = `data:image/svg+xml,${encodeURIComponent(badgedIcon)}`;
      return () => {
        icon.href = plain;
      };
    },
  );
  return (
    <>
      <Keys data={props.data} />
      <TaskChangesContext value={changes}>
        <Show when={props.desk()} fallback={<PhoneLayout>{page()}</PhoneLayout>}>
          <DesktopLayout>{page()}</DesktopLayout>
        </Show>
      </TaskChangesContext>
      <UpdateDialog />
      <Toasts list={props.data.toasts.list()} onDismiss={props.data.toasts.dismiss} />
    </>
  );
}

/**
 * The frame around every route: the app's data, the layout of this form factor (one each, same
 * routes and data), the keys. In public mode, the sign-in screen instead while nobody is signed
 * in, and the pairing screen while a browser reached through a private origin is not paired;
 * leaving the frame stops reading the server.
 */
export function Shell(props: { data: AppData; children: JSX.Element }) {
  const form = createIsDesk();
  const address = useAddress();
  onSettled(() => {
    const stopAuth = props.data.auth.start();
    return () => {
      stopAuth();
      form.stop();
    };
  });
  const signedOut = () => {
    const state = props.data.auth.state();
    return state.status === "signed_out" ? state : undefined;
  };
  return (
    <AppDataContext value={props.data}>
      <FormFactorContext value={{ desk: form.desk }}>
        <Switch
          fallback={
            <Frame data={props.data} desk={form.desk}>
              {props.children}
            </Frame>
          }
        >
          <Match when={signedOut()}>
            {(state) => <SignInScreen auth={props.data.auth} ended={state().ended} />}
          </Match>
          <Match when={props.data.auth.state().status === "unpaired"}>
            <PairScreen />
          </Match>
          {/* Not the frame before the server said who this is: started for nothing, its event
              socket would be closed for good when the pairing screen replaced it. */}
          <Match when={props.data.auth.state().status === "checking"}>{null}</Match>
          <Match when={address().view === "artifact"}>
            <ArtifactFrame data={props.data}>{props.children}</ArtifactFrame>
          </Match>
        </Switch>
        <UpdateLock />
      </FormFactorContext>
    </AppDataContext>
  );
}
