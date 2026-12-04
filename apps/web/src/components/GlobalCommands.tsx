import { useLocation, useNavigate } from "@solidjs/router";
import { onSettled, useContext } from "solid-js";
import type { Session } from "@calin/client/gen/Session";
import type { CommandId } from "../lib/shortcuts";
import { sessionIdFromPath, sessionPath } from "../panels/registry";
import { AppContext } from "../state/app";
import { dispatchKey, onCommand } from "../state/shortcuts";
import { sessionSort } from "../state/sessionSort";
import { listedOrder, needsYou, steppedSession } from "../state/sessionsList";

const pages: [CommandId, string][] = [
  ["new-session", "/"],
  ["open-work", "/work"],
  ["open-automations", "/automations"],
  ["open-usage", "/usage"],
  ["open-settings", "/settings"],
];

/**
 * The commands that mean something on every page, and the one keydown
 * listener of the app (workspace spec, section 3). Renders nothing.
 */
export function GlobalCommands() {
  const app = useContext(AppContext);
  const navigate = useNavigate();
  const location = useLocation();

  const step = (by: 1 | -1, wanted?: (session: Session) => boolean) => () => {
    const order = listedOrder(app.sessions(), sessionSort());
    const next = steppedSession(order, sessionIdFromPath(location.pathname), by, wanted);
    if (next) navigate(sessionPath(next.id));
  };
  const waiting = (session: Session) => needsYou(session.status);

  onSettled(() => {
    const undo = [
      ...pages.map(([id, path]) => onCommand(id, () => navigate(path))),
      onCommand("next-session", step(1)),
      onCommand("previous-session", step(-1)),
      onCommand("next-waiting", step(1, waiting)),
      onCommand("previous-waiting", step(-1, waiting)),
    ];
    document.addEventListener("keydown", dispatchKey);
    return () => {
      document.removeEventListener("keydown", dispatchKey);
      for (const one of undo) one();
    };
  });
  return null;
}
