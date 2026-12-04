import { fileURLToPath } from "node:url";
import solid from "@solidjs/vite-plugin";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig, lazyPlugins } from "vite-plus";

// The wire types and the API client, shared with apps/web (tsconfig.app.json names the same path).
const client = fileURLToPath(new URL("../../packages/client/src", import.meta.url));

export default defineConfig({
  fmt: {},
  lint: {
    jsPlugins: [{ name: "vite-plus", specifier: "vite-plus/oxlint-plugin" }],
    rules: {
      "vite-plus/prefer-vite-plus-imports": "error",
      "typescript/no-explicit-any": "error",
    },
    options: { typeAware: true, typeCheck: true },
  },
  resolve: { alias: { "@calin/client": client } },
  plugins: lazyPlugins(() => [solid(), tailwindcss()]),
  server: {
    // apps/web's dev server keeps 5173; both can run at once.
    port: 5174,
    fs: { allow: [".", client] },
    proxy: {
      // `make dev-server` listens here; `ws: true` carries /api/v1/ws through.
      "/api": { target: "http://127.0.0.1:4680", ws: true },
      // Sign-in in public mode: the browser navigates to these (api.rs).
      "/auth": { target: "http://127.0.0.1:4680" },
    },
  },
  test: {
    include: ["src/**/*.test.{ts,tsx}"],
    environment: "happy-dom",
    setupFiles: ["src/test/setup.ts"],
  },
});
