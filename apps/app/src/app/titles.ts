import { GITHUB_LABEL, href, SETTINGS_LABEL, type Address } from "./address";

/** A previewed issue or pull request names itself; Deployments has no preview. */
const PREVIEW_TITLE = {
  issues: "Issue",
  pulls: "Pull request",
  deployments: GITHUB_LABEL.deployments,
} as const;

/** What the phone's top bar says, and where its Back goes (none on the five bottom-bar places). */
export function phoneHeading(
  address: Address,
  taskTitle?: string,
): { title: string; back?: string } {
  const inbox = href({ view: "inbox" });
  switch (address.view) {
    case "inbox":
      return { title: "Calin" };
    case "task":
      return { title: taskTitle ?? "Task", back: inbox };
    case "artifact":
      return { title: "Artifact", back: inbox };
    case "github":
      return address.preview === undefined
        ? { title: "GitHub" }
        : {
            title: PREVIEW_TITLE[address.list],
            back: href({ view: "github", list: address.list }),
          };
    case "new":
      return { title: "New task" };
    case "search":
      return { title: "Search" };
    case "terminal":
      return { title: "Home terminal", back: inbox };
    case "settings":
      return address.page === undefined
        ? { title: "Settings" }
        : { title: SETTINGS_LABEL[address.page], back: href({ view: "settings" }) };
    case "archived":
      return { title: "Archived", back: inbox };
    case "setup":
      return { title: "Set up", back: inbox };
    case "pair":
      return { title: "Pair this browser", back: inbox };
    case "components":
      return { title: "Components", back: inbox };
    case "unknown":
      return { title: "Not found", back: inbox };
  }
}
