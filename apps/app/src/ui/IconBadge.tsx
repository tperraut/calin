/** A dot on the corner of an IconButton, given as its child: something there waits for the user. */
export function IconBadge(props: { tone: "question" | "error"; part: string }) {
  return (
    <span
      aria-hidden="true"
      data-part={props.part}
      class={[
        "absolute top-0.5 right-0.5 size-2 rounded-full",
        props.tone === "error" ? "bg-error" : "bg-question",
      ]}
    />
  );
}
