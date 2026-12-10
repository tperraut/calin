/** A check box with its words. */
export function Check(props: {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
}) {
  return (
    <label class="flex min-h-11 items-center gap-2 desk:min-h-0">
      <input
        type="checkbox"
        class="size-5 flex-none accent-accent desk:size-4"
        checked={props.checked}
        disabled={props.disabled}
        onChange={(event) => props.onChange(event.currentTarget.checked)}
      />
      {props.label}
    </label>
  );
}
