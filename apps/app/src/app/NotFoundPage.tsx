import { href } from "./address";

/** An address the app does not know. */
export function NotFoundPage() {
  return (
    <div class="flex flex-col items-start gap-2 p-6 text-muted">
      <p class="m-0">Nothing lives at this address.</p>
      <a href={href({ view: "inbox" })}>Go to the tasks</a>
    </div>
  );
}
