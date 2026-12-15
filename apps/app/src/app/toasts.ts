import { createSignal } from "solid-js";

export type Toast = {
  id: number;
  tone: "done" | "error";
  text: string;
  lines: readonly string[];
};

/** Only a notice of success goes by itself: one of failure stays until dismissed. */
export const TOAST_SHOWN_FOR = 6000;

export type ToastsStore = ReturnType<typeof createToasts>;

export function createToasts() {
  const [list, setList] = createSignal<readonly Toast[]>([]);
  let next = 1;
  const dismiss = (id: number) => setList((now) => now.filter((toast) => toast.id !== id));
  return {
    list,
    dismiss,
    show(toast: Omit<Toast, "id">) {
      const id = next++;
      setList((now) => [...now, { ...toast, id }]);
      if (toast.tone === "done") setTimeout(() => dismiss(id), TOAST_SHOWN_FOR);
    },
  };
}
