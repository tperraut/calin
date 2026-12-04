import { createRouter } from "@solidjs/router";
import { lazy } from "solid-js";
import { App } from "./App";

export const Router = createRouter({
  routes: [
    { path: "/dev/components", component: lazy(() => import("../features/dev/ComponentsPage")) },
    { path: "*rest", component: App },
  ],
});
