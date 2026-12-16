import { createRouter } from "@solidjs/router";
import { lazy } from "solid-js";
import { ArchivedPage } from "../features/archived";
import { ArtifactPage } from "../features/artifacts";
import { GitHubPage } from "../features/github";
import { NewTaskPage } from "../features/newtask";
import { PairPage } from "../features/pairing";
import { SearchPage } from "../features/search";
import { SettingsPage } from "../features/settings";
import { SetupPage } from "../features/setup";
import { InboxPage } from "../features/tasks";
import { HomeTerminalPage } from "../features/terminal";
import { GITHUB_LISTS, SETTINGS_PAGES, TOOLS } from "./address";
import { NotFoundPage } from "./NotFoundPage";
import { RemovedToolPage } from "./RemovedToolPage";
import { TaskPage } from "./TaskPage";

// The addresses of docs/guide.md. address.ts reads and writes them; this table only picks the
// page. Each page comes from its lot's folder, so a lot never edits this file to fill its screen.
export const Router = createRouter({
  routes: [
    { path: "/", component: InboxPage },
    { path: "/tasks/:task/artifacts/view", component: ArtifactPage },
    { path: "/tasks/:task/:tool?", component: TaskPage, matchFilters: { tool: [...TOOLS] } },
    { path: "/tasks/:task/ship", component: RemovedToolPage },
    { path: "/github/:list", component: GitHubPage, matchFilters: { list: [...GITHUB_LISTS] } },
    { path: "/new", component: NewTaskPage },
    { path: "/archived", component: ArchivedPage },
    { path: "/setup", component: SetupPage },
    { path: "/search", component: SearchPage },
    { path: "/terminal", component: HomeTerminalPage },
    { path: "/pair", component: PairPage },
    {
      path: "/settings/:page?",
      component: SettingsPage,
      matchFilters: { page: [...SETTINGS_PAGES] },
    },
    // A development page: its code loads only when it is opened.
    { path: "/dev/components", component: lazy(() => import("../features/dev/ComponentsPage")) },
    { path: "*404", component: NotFoundPage },
  ],
});
