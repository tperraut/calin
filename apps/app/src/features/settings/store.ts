// The settings being edited: what the server stores, what the user changed, and the result of
// the last save. One store per API client, so every settings page edits the same draft and one
// Save keeps all of it.
import type { Api } from "@calin/client/api/http";
import type { BrowserStatus } from "@calin/client/gen/BrowserStatus";
import type { Settings } from "@calin/client/gen/Settings";
import { createSignal, onSettled, useContext } from "solid-js";
import { AppDataContext } from "../../app/data";
import { messageOf } from "../../app/errors";

export type SettingsApi = Pick<Api, "getSettings" | "putSettings" | "getBrowser">;
export type SettingsStore = ReturnType<typeof createSettingsStore>;

export type Notice = { kind: "saving" | "saved" | "failed"; text: string };

/** Whether the server lets this browser change settings (`PUT /settings` needs a paired one). */
export const mayChange = (browser: BrowserStatus | undefined): boolean =>
  browser === undefined || browser.public || browser.paired;

export function createSettingsStore(api: SettingsApi) {
  const [saved, setSaved] = createSignal<Settings | undefined>();
  const [draft, setDraft] = createSignal<Settings | undefined>();
  const [problem, setProblem] = createSignal<string | undefined>();
  const [browser, setBrowser] = createSignal<BrowserStatus | undefined>();
  const [notice, setNotice] = createSignal<Notice | undefined>();
  let inFlight: Promise<void> | undefined;

  const dirty = (): boolean => JSON.stringify(draft()) !== JSON.stringify(saved());

  const load = (): Promise<void> => {
    inFlight ??= Promise.all([api.getSettings(), api.getBrowser().catch(() => undefined)])
      .then(([settings, status]) => {
        setBrowser(status);
        setSaved(settings);
        // Edits the user has not saved stay: reading again must not erase them.
        if (!dirty() || draft() === undefined) setDraft(settings);
        setProblem(undefined);
      })
      .catch((error: unknown) => {
        setProblem(messageOf(error));
      })
      .finally(() => {
        inFlight = undefined;
      });
    return inFlight;
  };

  return {
    /** What the page edits; `undefined` until the server answered. */
    draft,
    /** Why the settings could not be read, until they can. */
    problem,
    dirty,
    notice,
    canSave: (): boolean => mayChange(browser()),
    /** Reads the settings; a read while one runs is shared. */
    load,
    /** Changes some fields of the draft. */
    edit(change: Partial<Settings>): void {
      const current = draft();
      if (current === undefined) return;
      setDraft({ ...current, ...change });
      setNotice(undefined);
    },
    discard(): void {
      setDraft(saved());
      setNotice(undefined);
    },
    /** What the server stores, as last read or saved (not the unsaved edits of `draft`). */
    saved,
    /**
     * Saves `patch` over the stored settings, not over the draft: edits not saved yet stay edits.
     * Answers the server's refusal in words, or `undefined` when it kept them.
     */
    async saveStored(patch: Partial<Settings>): Promise<string | undefined> {
      const base = saved();
      if (base === undefined) return "The settings were not read yet.";
      const wasDirty = dirty();
      try {
        const stored = await api.putSettings({ ...base, ...patch });
        setSaved(stored);
        const changed = Object.fromEntries(
          Object.keys(patch).map((key) => [key, stored[key as keyof Settings]]),
        );
        setDraft(wasDirty ? ({ ...draft(), ...changed } as Settings) : stored);
        setNotice(undefined);
        return undefined;
      } catch (error) {
        return messageOf(error);
      }
    },
    /** Sends the draft; the notice says whether the server kept it, and why not when it did not. */
    async save(): Promise<void> {
      const current = draft();
      if (current === undefined) return;
      setNotice({ kind: "saving", text: "Saving…" });
      try {
        const stored = await api.putSettings(current);
        setSaved(stored);
        setDraft(stored);
        setNotice({ kind: "saved", text: "Saved." });
      } catch (error) {
        setNotice({ kind: "failed", text: `Not saved: ${messageOf(error)}` });
      }
    },
  };
}

const stores = new WeakMap<SettingsApi, SettingsStore>();

/** The store of this API client. */
export function settingsStoreOf(api: SettingsApi): SettingsStore {
  let store = stores.get(api);
  if (store === undefined) {
    store = createSettingsStore(api);
    stores.set(api, store);
  }
  return store;
}

/** The store of the running app, read now: what a settings page edits. */
export function useSettingsStore(): SettingsStore {
  const { api } = useContext(AppDataContext);
  const store = settingsStoreOf(api);
  onSettled(() => {
    void store.load();
  });
  return store;
}
