/** A check box with its words. */
export function Check(props: {
  label: string;
  checked: boolean;
  onChange?: (checked: boolean) => void;
  disabled?: boolean;
  color?: string;
}) {
  return (
    <label class="flex min-h-11 min-w-0 items-center gap-2 desk:min-h-0">
      <input
        type="checkbox"
        aria-label={props.label}
        class="size-5 flex-none accent-accent desk:size-4"
        style={
          props.color
            ? { "accent-color": props.color, color: props.color, outline: "1px solid currentColor" }
            : undefined
        }
        checked={props.checked}
        disabled={!props.onChange || props.disabled}
        onChange={(event) => props.onChange?.(event.currentTarget.checked)}
      />
      <span class="min-w-0 break-words" style={{ color: props.color }}>
        {props.label}
      </span>
    </label>
  );
}
