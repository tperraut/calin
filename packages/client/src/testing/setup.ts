import { beforeEach } from "vite-plus/test";

// What one test stored (a pairing key) must not seed the next one.
beforeEach(() => {
  localStorage.clear();
});
