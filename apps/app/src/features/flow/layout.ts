// Where the Flow view puts things: a star with the planner in the centre and every other node
// on an ellipse around it, links between box borders, and the pan and zoom of the view. Pure:
// node sizes are measured by the page and handed in, so a box always wraps its content.

export type Point = { readonly x: number; readonly y: number };
export type Size = { readonly w: number; readonly h: number };
/** A box by its centre and its size. */
export type Box = Point & Size;
/** The view: a world point p shows at p * k + (x, y) on screen. */
export type View = { readonly x: number; readonly y: number; readonly k: number };

export const MIN_ZOOM = 0.3;
/** On a phone the fit does not go below this: a small team shows whole, a large one stays a drag away. */
export const PHONE_FLOOR = 0.5;
export const MAX_ZOOM = 2;
/** Room between the planner and a node around it: a link long enough for its counts and arrow. */
export const CENTRE_GAP = 128;
/** Room between two nodes around the planner. */
export const RING_GAP = 24;
/** How far apart two links of the same pair run, side by side. */
export const LANE = 10;
/** Room between the box of counts in the middle of a link and its arrowhead. */
export const ARROW_CLEARANCE = 12;
/** What a box of links' counts takes, about: the layout keeps this much room in the middle. */
export const PILL: Size = { w: 56, h: 20 };

/** How much wider than tall the ellipse is, unless the viewport asks for another shape. */
export const WIDE = 1.6;
/** The shapes `fittedStar` tries: from taller than wide to much wider than tall. */
const RATIOS = [0.6, 0.8, 1, 1.2, 1.4, 1.6, 1.8, 2, 2.2, 2.4];

/** The distance from a box's centre to its border, going in direction (dx, dy). */
function reach(box: Size, dx: number, dy: number): number {
  const length = Math.hypot(dx, dy);
  if (length === 0) return 0;
  const ux = Math.abs(dx / length);
  const uy = Math.abs(dy / length);
  const tx = ux === 0 ? Infinity : box.w / 2 / ux;
  const ty = uy === 0 ? Infinity : box.h / 2 / uy;
  return Math.min(tx, ty);
}

/** The free length of the straight line between two boxes' borders; 0 when they overlap. */
export function borderGap(a: Box, b: Box): number {
  const dx = b.x - a.x;
  const dy = b.y - a.y;
  return Math.max(0, Math.hypot(dx, dy) - reach(a, dx, dy) - reach(b, -dx, -dy));
}

/** The room between two boxes along the axis that separates them; negative when they overlap. */
export function boxGap(a: Box, b: Box): number {
  const gx = Math.abs(a.x - b.x) - (a.w + b.w) / 2;
  const gy = Math.abs(a.y - b.y) - (a.h + b.h) / 2;
  return Math.max(gx, gy);
}

/**
 * The star: `centre` at the origin, `ring` on an ellipse around it in order, clockwise from
 * the top. The ellipse grows until every node keeps `RING_GAP` from the others and
 * `CENTRE_GAP` from the centre, whatever their sizes.
 */
export function starLayout(
  centre: string,
  ring: readonly string[],
  sizeOf: (id: string) => Size,
  ratio = WIDE,
): Map<string, Box> {
  const middle: Box = { x: 0, y: 0, ...sizeOf(centre) };
  const sizes = ring.map(sizeOf);
  const angles = ring.map((_, index) => -Math.PI / 2 + (2 * Math.PI * index) / ring.length);
  const place = (radius: number): Box[] =>
    sizes.map((size, index) => ({
      x: Math.round(Math.cos(angles[index]) * radius * ratio),
      y: Math.round(Math.sin(angles[index]) * radius),
      ...size,
    }));
  const fits = (boxes: readonly Box[]): boolean =>
    boxes.every(
      (box, index) =>
        borderGap(middle, box) >= CENTRE_GAP &&
        boxGap(middle, box) > 0 &&
        boxes.slice(index + 1).every((other) => boxGap(box, other) >= RING_GAP),
    );
  let radius = 40;
  let boxes = place(radius);
  // Grows by steps: a few dozen at most for a dozen agents.
  for (let step = 0; step < 400 && !fits(boxes); step += 1) {
    radius *= 1.05;
    boxes = place(radius);
  }
  const laid = new Map<string, Box>([[centre, middle]]);
  ring.forEach((id, index) => laid.set(id, boxes[index]));
  return laid;
}

/** The smallest area that holds every box. */
export function boundsOf(boxes: Iterable<Box>): { x0: number; y0: number; x1: number; y1: number } {
  let x0 = Infinity;
  let y0 = Infinity;
  let x1 = -Infinity;
  let y1 = -Infinity;
  for (const box of boxes) {
    x0 = Math.min(x0, box.x - box.w / 2);
    y0 = Math.min(y0, box.y - box.h / 2);
    x1 = Math.max(x1, box.x + box.w / 2);
    y1 = Math.max(y1, box.y + box.h / 2);
  }
  return x0 === Infinity ? { x0: 0, y0: 0, x1: 0, y1: 0 } : { x0, y0, x1, y1 };
}

export const clampZoom = (k: number): number =>
  Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, Math.round(k * 100) / 100));

/** How large `boxes` can show in `viewport`, before any limit on the zoom. */
function fitScale(boxes: Iterable<Box>, viewport: Size, margin: number): number {
  const { x0, y0, x1, y1 } = boundsOf(boxes);
  const room = { w: Math.max(1, viewport.w - 2 * margin), h: Math.max(1, viewport.h - 2 * margin) };
  return Math.min(room.w / Math.max(1, x1 - x0), room.h / Math.max(1, y1 - y0));
}

/**
 * The star whose shape shows largest in `viewport`: wide on a wide screen, tall on a phone,
 * so a dozen agents stay as readable as the room allows.
 */
export function fittedStar(
  centre: string,
  ring: readonly string[],
  sizeOf: (id: string) => Size,
  viewport: Size | undefined,
  margin = 24,
): Map<string, Box> {
  if (viewport === undefined || viewport.w <= 0 || viewport.h <= 0)
    return starLayout(centre, ring, sizeOf);
  let best = starLayout(centre, ring, sizeOf);
  let bestScale = fitScale(best.values(), viewport, margin);
  for (const ratio of RATIOS) {
    const laid = starLayout(centre, ring, sizeOf, ratio);
    const scale = fitScale(laid.values(), viewport, margin);
    if (scale > bestScale + 1e-6) {
      best = laid;
      bestScale = scale;
    }
  }
  return best;
}

/**
 * The view that shows every box in `viewport`, with `margin` around, never larger than life.
 * When that would go below `floor`, the view stays at `floor`, centred on the origin (the
 * planner): readable, the rest a drag away.
 */
export function fitView(boxes: Iterable<Box>, viewport: Size, margin = 24, floor = MIN_ZOOM): View {
  const list = [...boxes];
  const { x0, y0, x1, y1 } = boundsOf(list);
  const k = clampZoom(Math.min(1, fitScale(list, viewport, margin)));
  if (k < floor) return { k: floor, x: viewport.w / 2, y: viewport.h / 2 };
  return { k, x: viewport.w / 2 - ((x0 + x1) / 2) * k, y: viewport.h / 2 - ((y0 + y1) / 2) * k };
}

/** Zooms to `k` keeping the world point under `at` (a point of the viewport) where it is. */
export function zoomAt(view: View, at: Point, k: number): View {
  const next = clampZoom(k);
  const f = next / view.k;
  return { k: next, x: at.x - (at.x - view.x) * f, y: at.y - (at.y - view.y) * f };
}

export const panBy = (view: View, dx: number, dy: number): View => ({
  ...view,
  x: view.x + dx,
  y: view.y + dy,
});

/** The world point under a point of the viewport. */
export const toWorld = (view: View, at: Point): Point => ({
  x: (at.x - view.x) / view.k,
  y: (at.y - view.y) / view.k,
});

/** A link drawn as a quadratic curve (a straight line when `c` is its middle). */
export type Curve = { readonly a: Point; readonly c: Point; readonly b: Point };

export function curvePoint(curve: Curve, t: number): Point {
  const u = 1 - t;
  return {
    x: u * u * curve.a.x + 2 * u * t * curve.c.x + t * t * curve.b.x,
    y: u * u * curve.a.y + 2 * u * t * curve.c.y + t * t * curve.b.y,
  };
}

/** The direction of the curve at `t`, in degrees. */
export function curveAngle(curve: Curve, t: number): number {
  const dx = 2 * (1 - t) * (curve.c.x - curve.a.x) + 2 * t * (curve.b.x - curve.c.x);
  const dy = 2 * (1 - t) * (curve.c.y - curve.a.y) + 2 * t * (curve.b.y - curve.c.y);
  return (Math.atan2(dy, dx) * 180) / Math.PI;
}

export const curvePath = (curve: Curve): string =>
  `M${curve.a.x.toFixed(1)} ${curve.a.y.toFixed(1)}Q${curve.c.x.toFixed(1)} ${curve.c.y.toFixed(1)} ${curve.b.x.toFixed(1)} ${curve.b.y.toFixed(1)}`;

/** Where a ray from a box's centre toward `toward` leaves the box. */
function exitPoint(box: Box, toward: Point): Point {
  const dx = toward.x - box.x;
  const dy = toward.y - box.y;
  const length = Math.hypot(dx, dy);
  if (length === 0) return box;
  const r = reach(box, dx, dy) + 4;
  return { x: box.x + (dx / length) * r, y: box.y + (dy / length) * r };
}

/**
 * The line between two nodes. A link that touches the centre is straight; one between two
 * nodes of the ring bows outward, away from the centre, so it does not cross the planner.
 * `lane` moves it sideways, so the links of one pair run side by side.
 */
export function linkCurve(from: Box, to: Box, centre: Point, straight: boolean, lane = 0): Curve {
  const dx = to.x - from.x;
  const dy = to.y - from.y;
  const length = Math.hypot(dx, dy) || 1;
  const normal = { x: -dy / length, y: dx / length };
  const mid = { x: (from.x + to.x) / 2, y: (from.y + to.y) / 2 };
  let control = mid;
  if (!straight) {
    let out = { x: mid.x - centre.x, y: mid.y - centre.y };
    const away = Math.hypot(out.x, out.y);
    // Two nodes facing each other across the centre: bow to one side.
    out = away < 1 ? normal : { x: out.x / away, y: out.y / away };
    control = { x: mid.x + out.x * length * 0.35, y: mid.y + out.y * length * 0.35 };
  }
  const shift = (p: Point): Point => ({ x: p.x + normal.x * lane, y: p.y + normal.y * lane });
  return {
    a: shift(exitPoint(from, control)),
    c: shift(control),
    b: shift(exitPoint(to, control)),
  };
}

/** About how long a curve is: enough to place things along it. */
export function curveLength(curve: Curve): number {
  let length = 0;
  let last = curve.a;
  for (let step = 1; step <= 8; step += 1) {
    const next = curvePoint(curve, step / 8);
    length += Math.hypot(next.x - last.x, next.y - last.y);
    last = next;
  }
  return length;
}

/**
 * Where the arrowhead of a link sits and which way it points: past the box of counts in its
 * middle, toward where the link goes, so the box never hides it.
 */
export function arrowOf(curve: Curve, middle: Size = PILL): { at: Point; angle: number } {
  const rad = (curveAngle(curve, 0.5) * Math.PI) / 180;
  const past = reach(middle, Math.cos(rad), Math.sin(rad)) + ARROW_CLEARANCE;
  const t = Math.min(0.9, 0.5 + past / Math.max(1, curveLength(curve)));
  return { at: curvePoint(curve, t), angle: curveAngle(curve, t) };
}

/** Sideways places for `count` links of one pair, around the middle. */
export const lanes = (count: number): number[] =>
  Array.from({ length: count }, (_, index) => (index - (count - 1) / 2) * LANE);
