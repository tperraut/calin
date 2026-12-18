import { createSignal, onCleanup } from "solid-js";
import { copyText } from "../app/clipboard";
import { IconButton } from "./IconButton";

const COPIED_MS = 1500;

export function CopyButton(props: { text: string; label: string; class?: string }) {
  const [copied, setCopied] = createSignal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(timer));
  const copy = async () => {
    if (!(await copyText(props.text))) return;
    setCopied(true);
    clearTimeout(timer);
    timer = setTimeout(() => setCopied(false), COPIED_MS);
  };
  return (
    <IconButton
      icon={copied() ? "copied" : "copy"}
      label={copied() ? "Copied" : props.label}
      class={props.class}
      onClick={() => void copy()}
    />
  );
}
