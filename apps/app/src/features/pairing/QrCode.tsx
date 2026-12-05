import { createMemo } from "solid-js";
import { QR_MARGIN, qrModules, qrPath } from "./model";

/**
 * A QR code of `text`, drawn as inline SVG (the page's CSP allows no other image source). Black
 * on white whatever the theme: a camera reads dark modules on a light ground.
 */
export function QrCode(props: { text: string; label: string }) {
  const modules = createMemo(() => qrModules(props.text));
  const size = () => modules().length + 2 * QR_MARGIN;
  return (
    <svg
      role="img"
      aria-label={props.label}
      viewBox={`0 0 ${size()} ${size()}`}
      shape-rendering="crispEdges"
      class="block size-56 flex-none rounded-box"
      data-part="pairing-qr"
    >
      <rect width={size()} height={size()} fill="#ffffff" />
      <path d={qrPath(modules())} fill="#000000" />
    </svg>
  );
}
