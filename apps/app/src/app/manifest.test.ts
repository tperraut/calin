import { describe, expect, it } from "vite-plus/test";
import manifestText from "../../public/manifest.webmanifest?raw";
import workerText from "../../public/sw.js?raw";
import indexHtml from "../../index.html?raw";

// `public/` is copied as it is to the root of the build, so these are the files the build serves.
const publicPngs = import.meta.glob<string>("../../public/**/*.png", {
  query: "?inline",
  import: "default",
  eager: true,
});

/** Width and height from a PNG's header (its IHDR chunk). */
function pngSize(dataUrl: string): { width: number; height: number } {
  const bytes = Uint8Array.from(atob(dataUrl.slice(dataUrl.indexOf(",") + 1)), (char) =>
    char.charCodeAt(0),
  );
  const signature = new Uint8Array([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]);
  expect(bytes.slice(0, 8)).toEqual(signature);
  expect(String.fromCharCode(...bytes.slice(12, 16))).toBe("IHDR");
  const view = new DataView(bytes.buffer);
  return { width: view.getUint32(16), height: view.getUint32(20) };
}

function publicFile(src: string): string {
  const data = publicPngs[`../../public${src}`];
  if (data === undefined) throw new Error(`${src} is not in public/`);
  return data;
}

type Icon = { src: string; sizes: string; type: string; purpose?: string };

describe("the web app manifest", () => {
  const manifest = JSON.parse(manifestText) as Record<string, unknown>;

  it("has what makes the app installable", () => {
    expect(manifest).toMatchObject({
      name: "Calin",
      short_name: "Calin",
      display: "standalone",
      start_url: "/",
      scope: "/",
    });
    // The bars' and the window's colours (docs/design/redesign/README.md, "Colours").
    expect(manifest.theme_color).toBe("#0d1117");
    expect(manifest.background_color).toBe("#161b22");
  });

  it("names icons at 192 and 512 px and a maskable one, each present at its stated size", () => {
    const icons = manifest.icons as Icon[];
    const sizes = icons.map((icon) => `${icon.sizes} ${icon.purpose ?? "any"}`);
    expect(sizes).toEqual(
      expect.arrayContaining(["192x192 any", "512x512 any", "512x512 maskable"]),
    );
    for (const icon of icons) {
      expect(icon.type).toBe("image/png");
      const [width, height] = icon.sizes.split("x").map(Number);
      expect(pngSize(publicFile(icon.src))).toEqual({ width, height });
    }
  });

  it("is linked from the page with the favicon, and with what iOS reads instead", () => {
    expect(indexHtml).toContain('<link rel="manifest" href="/manifest.webmanifest" />');
    expect(indexHtml).toContain('<link rel="icon" type="image/svg+xml" href="/favicon.svg" />');
    expect(indexHtml).toContain('<meta name="apple-mobile-web-app-capable" content="yes" />');
    expect(indexHtml).toContain('<meta name="theme-color" content="#0d1117" />');
    const touchIcon = /<link rel="apple-touch-icon" href="([^"]+)"/.exec(indexHtml)?.[1] ?? "";
    expect(pngSize(publicFile(touchIcon))).toEqual({ width: 180, height: 180 });
  });
});

describe("the service worker left by the old app", () => {
  it("is replaced by one that clears its caches and unregisters itself", () => {
    expect(workerText).toContain("skipWaiting()");
    expect(workerText).toContain("caches.delete(key)");
    expect(workerText).toContain("self.registration.unregister()");
    // Nothing is served from it: no fetch, push or notification handler.
    expect(workerText).not.toMatch(/"(fetch|push|notificationclick)"/);
  });
});
