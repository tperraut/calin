// Authorised devices, on Settings, This browser: who may use this Calin, and revoking one (GitHub
// work spec, section 7.2). Local mode lists the paired browsers; public mode the signed-in
// browsers and the device tokens, and makes a token. A token's secret is shown once, from memory.
import type { CreatedDeviceToken } from "@calin/client/gen/CreatedDeviceToken";
import type { JSX } from "@solidjs/web";
import { createSignal, For, onSettled, Show, useContext } from "solid-js";
import { copyText } from "../../app/clipboard";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";
import { Button } from "../../ui/Button";
import { Chip } from "../../ui/Chip";
import { ConfirmDialog } from "../../ui/Dialog";
import { Failure } from "../../ui/Failure";
import { Card, Field } from "../../ui/Form";
import { Icon } from "../../ui/Icon";
import { IconButton } from "../../ui/IconButton";
import { agoOf } from "../github/model";
import { Note, TextInput } from "../settings/controls";
import {
  accountDevices,
  pairedDevices,
  revocationOf,
  tokenNameProblem,
  type Device,
} from "./devices";

const TITLE = "Authorised devices";

/** Local mode: the paired browsers. `onSelfRevoked` runs once this browser unpaired itself. */
export function PairedDevices(props: { onSelfRevoked: () => void }) {
  const { api } = useContext(AppDataContext);
  const [devices, setDevices] = createSignal<readonly Device[] | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  const load = () =>
    api.listBrowsers().then(
      (browsers) => {
        setDevices(pairedDevices(browsers));
        setProblem(undefined);
      },
      (error: unknown) =>
        setProblem(`The paired browsers could not be listed: ${messageOf(error)}`),
    );
  onSettled(() => void load());
  const revoke = async (device: Device) => {
    await api.revokeBrowser(device.id, device.current);
    if (device.current) props.onSelfRevoked();
    else await load();
  };
  return (
    <DeviceList devices={devices()} problem={problem()} onRevoke={revoke}>
      <Note>
        Paired browsers may start tasks, answer agents, change settings and confirm actions. The
        only paired browser stays: to start over, stop Calin, delete browsers.json in its data
        directory and start it again.
      </Note>
    </DeviceList>
  );
}

/** Public mode: the signed-in browsers and the device tokens of whoever is signed in. */
export function AccountDevices() {
  const { api, auth } = useContext(AppDataContext);
  const [devices, setDevices] = createSignal<readonly Device[] | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  const load = () =>
    Promise.all([api.listAuthSessions(), api.listDeviceTokens()]).then(
      ([sessions, tokens]) => {
        setDevices(accountDevices(sessions, tokens));
        setProblem(undefined);
      },
      (error: unknown) => setProblem(`The devices could not be listed: ${messageOf(error)}`),
    );
  onSettled(() => void load());
  const revoke = async (device: Device) => {
    if (device.kind === "session" && device.current) {
      // The cookie goes with the session: the app shows that it signed out.
      await auth.signOut();
      return;
    }
    if (device.kind === "session") await api.revokeAuthSession(device.id);
    else await api.revokeDeviceToken(device.id);
    await load();
  };
  return (
    <DeviceList devices={devices()} problem={problem()} onRevoke={revoke}>
      <NewToken onCreated={() => void load()} />
    </DeviceList>
  );
}

/** The card: one row per device, the dialog that asks before revoking, and what `children` adds. */
function DeviceList(props: {
  devices: readonly Device[] | undefined;
  problem: string | undefined;
  onRevoke: (device: Device) => Promise<void>;
  children?: JSX.Element;
}) {
  const [asking, setAsking] = createSignal<Device | undefined>();
  const [busy, setBusy] = createSignal(false);
  const [refused, setRefused] = createSignal<string | undefined>();
  const revocation = () => {
    const device = asking();
    return device === undefined ? undefined : revocationOf(device);
  };
  const revoke = async () => {
    const device = asking();
    if (device === undefined) return;
    setBusy(true);
    setRefused(undefined);
    try {
      await props.onRevoke(device);
      setAsking(undefined);
    } catch (error) {
      setRefused(`Not revoked: ${messageOf(error)}`);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Card title={TITLE} count={props.devices?.length}>
      <Show when={props.problem}>
        {(why) => (
          <div class="px-4 py-3">
            <Failure message={why()} />
          </div>
        )}
      </Show>
      <For each={props.devices}>
        {(device) => (
          <DeviceRow
            device={device}
            onRevoke={() => {
              setRefused(undefined);
              setAsking(device);
            }}
          />
        )}
      </For>
      {props.children}
      <ConfirmDialog
        open={asking() !== undefined}
        title={revocation()?.title ?? ""}
        confirm={revocation()?.confirm ?? ""}
        busy={busy()}
        problem={refused()}
        onConfirm={() => void revoke()}
        onClose={() => setAsking(undefined)}
      >
        <p class="m-0 text-muted">{revocation()?.text}</p>
      </ConfirmDialog>
    </Card>
  );
}

function DeviceRow(props: { device: Device; onRevoke: () => void }) {
  const action = () => revocationOf(props.device).action;
  return (
    <div
      class="flex items-start gap-3 border-t border-line px-4 py-3 first:border-t-0"
      data-part="device"
      data-device-id={props.device.id}
    >
      <div class="flex min-w-0 flex-1 flex-col gap-1">
        <div class="flex min-w-0 flex-wrap items-center gap-2">
          <span class="min-w-0 font-medium wrap-anywhere" title={props.device.title}>
            {props.device.label}
          </span>
          <Show when={props.device.current}>
            <Chip color="var(--c-accent)">This browser</Chip>
          </Show>
        </div>
        <div class="flex flex-wrap gap-x-3 text-small text-muted">
          <span>{props.device.kindLabel}</span>
          <span>
            {props.device.sinceLabel} {agoOf(props.device.since)}
          </span>
          <span>
            {props.device.lastSeen === null
              ? props.device.kind === "token"
                ? "Never used"
                : "Last seen unknown"
              : `${props.device.kind === "paired" ? "Last seen" : "Last used"} ${agoOf(props.device.lastSeen)}`}
          </span>
        </div>
      </div>
      <IconButton
        icon="revoke"
        label={action()}
        tooltip={props.device.kept ?? action()}
        variant="boxed"
        disabled={props.device.kept !== undefined}
        onClick={props.onRevoke}
      />
    </div>
  );
}

/** Makes a device token, and shows its secret this once (remote-access spec, section 4). */
function NewToken(props: { onCreated: () => void }) {
  const { api } = useContext(AppDataContext);
  const [name, setName] = createSignal("");
  const [problem, setProblem] = createSignal<string | undefined>();
  const [busy, setBusy] = createSignal(false);
  // The secret: in memory only, until Done or until the page goes away.
  const [created, setCreated] = createSignal<CreatedDeviceToken | undefined>();
  const [copied, setCopied] = createSignal<string | undefined>();
  const create = async () => {
    const wanted = name().trim();
    const invalid = tokenNameProblem(wanted);
    setProblem(invalid);
    if (invalid !== undefined || busy()) return;
    setBusy(true);
    try {
      setCreated(await api.createDeviceToken({ name: wanted }));
      setCopied(undefined);
      setName("");
      props.onCreated();
    } catch (error) {
      setProblem(`Not created: ${messageOf(error)}`);
    } finally {
      setBusy(false);
    }
  };
  const copy = async (secret: string) =>
    setCopied(
      (await copyText(secret))
        ? "Copied."
        : "This browser did not let the page copy: select the token and copy it.",
    );
  return (
    <Field
      label="New device token"
      hint="For the calin command and scripts, which cannot sign in with a browser."
    >
      <Show
        when={created()}
        fallback={
          <>
            <form
              class="flex flex-wrap items-center gap-2"
              onSubmit={(event) => {
                event.preventDefault();
                void create();
              }}
            >
              <div class="min-w-0 flex-1 basis-48">
                <TextInput
                  label="Name of the new token"
                  value={name()}
                  onInput={(value) => {
                    setName(value);
                    setProblem(undefined);
                  }}
                  placeholder="Laptop CLI"
                />
              </div>
              <Button type="submit" variant="primary" disabled={busy()}>
                Create token
              </Button>
            </form>
            <Failure message={problem()} />
          </>
        }
      >
        {(token) => (
          <div role="region" aria-label="New device token" class="flex flex-col gap-2">
            <p class="m-0">
              Token for <span class="font-medium wrap-anywhere">{token().info.name}</span>. This is
              the only time it is shown.
            </p>
            <code class="block break-all rounded-small bg-window px-2 py-2 font-code text-mono select-all">
              {token().token}
            </code>
            <div class="flex flex-wrap items-center gap-3">
              <Button size="small" onClick={() => void copy(token().token)}>
                <Icon name="copy" size={16} />
                Copy token
              </Button>
              <Button size="small" onClick={() => setCreated(undefined)}>
                Done
              </Button>
              <Show when={copied()}>
                {(said) => (
                  <span role="status" class="text-small text-muted">
                    {said()}
                  </span>
                )}
              </Show>
            </div>
          </div>
        )}
      </Show>
    </Field>
  );
}
