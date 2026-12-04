import { createContext, createSignal, type Accessor } from "solid-js";

/** The desk layout from this width up; below it, the phone layout. index.css's `desk` variant matches. */
export const DESK_QUERY = "(min-width: 1024px)";

/** Whether the window is wide enough for the desk layout, following resizes. */
export function createIsDesk(): { desk: Accessor<boolean>; stop: () => void } {
  const query = window.matchMedia(DESK_QUERY);
  const [desk, setDesk] = createSignal(query.matches);
  const follow = (event: MediaQueryListEvent) => setDesk(event.matches);
  query.addEventListener("change", follow);
  return { desk, stop: () => query.removeEventListener("change", follow) };
}

/** Which layout is on screen: the same routes and data serve both. */
export const FormFactorContext = createContext<{ desk: Accessor<boolean> }>();
