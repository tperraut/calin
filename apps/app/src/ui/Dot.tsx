/** A small round mark in a colour, hollow for what has not begun or has no state of its own. */
export function Dot(props: { color: string; hollow?: boolean }) {
  return (
    <span
      class="inline-block size-2 flex-none rounded-full"
      style={
        props.hollow === true ? { border: `1px solid ${props.color}` } : { background: props.color }
      }
    />
  );
}
