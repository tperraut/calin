import { defineConfig } from "vite-plus";

// Generated from crates/calin-proto by `make gen`; never reformatted or linted here.
const generated = ["src/gen/**"];

// The wire types and the API client that apps/web and apps/app both import as `@calin/client/*`.
// It is never built on its own: each app bundles what it imports.
export default defineConfig({
  fmt: { ignorePatterns: generated },
  lint: {
    ignorePatterns: generated,
    jsPlugins: [{ name: "vite-plus", specifier: "vite-plus/oxlint-plugin" }],
    rules: {
      "vite-plus/prefer-vite-plus-imports": "error",
      "typescript/no-explicit-any": "error",
    },
    options: { typeAware: true, typeCheck: true },
  },
  test: {
    include: ["src/**/*.test.ts"],
    environment: "happy-dom",
    setupFiles: ["src/testing/setup.ts"],
  },
});
