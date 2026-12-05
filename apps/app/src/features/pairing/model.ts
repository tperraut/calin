// Pairing links and their QR code (GitHub work spec, section 7). A link is
// `<origin>/pair#code=<code>`: the code rides in the fragment, which a browser never sends to a
// server or puts in a Referer, so it reaches no access log.
import qrcode from "qrcode-generator";
import { href } from "../../app/address";

const CODE_PARAM = "code";
/** A code as the server makes it is 8 letters and digits; a dash may group it. Anything else in a
 * link is ignored rather than shown in the field. */
const CODE_SHAPE = /^[A-Za-z0-9-]{1,16}$/;
/** The white border a scanner needs around a QR code, in modules (ISO/IEC 18004: 4). */
export const QR_MARGIN = 4;

/** The link another browser opens to pair with the Calin at `origin`, carrying `code`. */
export function pairingLink(origin: string, code: string): string {
  return `${origin}${href({ view: "pair" })}#${new URLSearchParams({ [CODE_PARAM]: code })}`;
}

/** The code a pairing link's fragment carries (`#code=ABCD2345`), when it has one of its shape. */
export function codeFromFragment(hash: string): string | undefined {
  const code = new URLSearchParams(hash.replace(/^#/, "")).get(CODE_PARAM)?.trim();
  return code !== undefined && CODE_SHAPE.test(code) ? code : undefined;
}

/** A code as people read and type it: two groups of four. The server ignores the dash. */
export const groupedCode = (code: string): string =>
  code.length === 8 ? `${code.slice(0, 4)}-${code.slice(4)}` : code;

/** Whether `hostname` names this computer only, as the server's guard reads it
 * (`is_loopback_authority`): `localhost`, 127.x.y.z or `[::1]`. A phone that opens it opens
 * itself. */
export function isLoopbackHost(hostname: string): boolean {
  const host = hostname.toLowerCase().replace(/^\[(.*)\]$/, "$1");
  return host === "localhost" || host === "::1" || /^127\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(host);
}

/**
 * The origins a pairing link may use, the one to offer first at the head (private network spec,
 * section 8): the page's own origin when it is one of the server's private origins, else those in
 * the order configured, then the page's own (another browser on this computer opens that one).
 */
export function linkOrigins(privateOrigins: readonly string[], current: string): string[] {
  if (privateOrigins.includes(current)) {
    return [current, ...privateOrigins.filter((origin) => origin !== current)];
  }
  return [...privateOrigins, current];
}

/** The modules of the QR code of `text`, row by row (`true` is dark): error correction M, the
 * smallest version that holds it. */
export function qrModules(text: string): boolean[][] {
  const qr = qrcode(0, "M");
  qr.addData(text);
  qr.make();
  const size = qr.getModuleCount();
  return Array.from({ length: size }, (_, row) =>
    Array.from({ length: size }, (_, column) => qr.isDark(row, column)),
  );
}

/** One SVG path that draws each dark module as a 1×1 square, inside a border of `QR_MARGIN`. */
export function qrPath(modules: readonly (readonly boolean[])[]): string {
  return modules
    .flatMap((row, y) =>
      row.map((dark, x) => (dark ? `M${x + QR_MARGIN} ${y + QR_MARGIN}h1v1h-1z` : "")),
    )
    .join("");
}
