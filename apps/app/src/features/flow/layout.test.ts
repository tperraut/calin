import { describe, expect, it } from "vite-plus/test";
import {
  arrowOf,
  borderGap,
  boxGap,
  CENTRE_GAP,
  clampZoom,
  curvePoint,
  fitView,
  linkCurve,
  MAX_ZOOM,
  MIN_ZOOM,
  PHONE_FLOOR,
  RING_GAP,
  starLayout,
  boundsOf,
  fittedStar,
  toWorld,
  zoomAt,
  type Box,
  type Size,
} from "./layout";

const NODE: Size = { w: 192, h: 96 };
const TALL = 0.8;
const ring = (count: number) => Array.from({ length: count }, (_, index) => `n${index}`);

/** Every pair keeps its room: the centre's links have room for their counts. */
function expectRoom(laid: Map<string, Box>, centre: string) {
  const middle = laid.get(centre)!;
  const others = [...laid].filter(([id]) => id !== centre).map(([, box]) => box);
  for (const box of others) expect(borderGap(middle, box)).toBeGreaterThanOrEqual(CENTRE_GAP);
  others.forEach((box, index) => {
    for (const other of others.slice(index + 1))
      expect(boxGap(box, other)).toBeGreaterThanOrEqual(RING_GAP);
  });
}

describe("the star layout", () => {
  it("puts the centre at the origin and the first node of the ring on top", () => {
    const laid = starLayout("planner", ["user", "coder"], () => NODE);
    expect(laid.get("planner")).toMatchObject({ x: 0, y: 0 });
    expect(laid.get("user")!.y).toBeLessThan(0);
    expect(laid.get("user")!.x).toBe(0);
    expect(laid.get("coder")!.y).toBeGreaterThan(0);
  });

  it.each([1, 2, 5, 11, 20])("keeps %i nodes around the centre apart", (count) => {
    for (const ratio of [undefined, TALL]) {
      const laid = starLayout("planner", ring(count), () => NODE, ratio);
      expect(laid.size).toBe(count + 1);
      expectRoom(laid, "planner");
    }
  });

  it("makes room for boxes of different sizes", () => {
    const sizes: Record<string, Size> = { planner: { w: 224, h: 140 }, n0: { w: 120, h: 60 } };
    const laid = starLayout("planner", ring(12), (id) => sizes[id] ?? { w: 224, h: 120 });
    expectRoom(laid, "planner");
  });

  it("gives the same places for the same team", () => {
    expect(starLayout("p", ring(6), () => NODE)).toEqual(starLayout("p", ring(6), () => NODE));
  });
});

describe("the view", () => {
  it("zooms toward the pointer: the point under it stays under it", () => {
    const view = { x: 40, y: -20, k: 1 };
    const pointer = { x: 300, y: 200 };
    const before = toWorld(view, pointer);
    const after = toWorld(zoomAt(view, pointer, 1.5), pointer);
    expect(after.x).toBeCloseTo(before.x);
    expect(after.y).toBeCloseTo(before.y);
  });

  it("keeps the zoom between its limits", () => {
    expect(clampZoom(0.01)).toBe(MIN_ZOOM);
    expect(clampZoom(9)).toBe(MAX_ZOOM);
    expect(zoomAt({ x: 0, y: 0, k: 1 }, { x: 0, y: 0 }, 50).k).toBe(MAX_ZOOM);
  });

  it("fits every box in the viewport, never above full size", () => {
    const laid = starLayout("planner", ring(11), () => NODE);
    const viewport = { w: 800, h: 520 };
    const view = fitView(laid.values(), viewport);
    expect(view.k).toBeLessThan(1);
    for (const box of laid.values()) {
      expect((box.x - box.w / 2) * view.k + view.x).toBeGreaterThanOrEqual(0);
      expect((box.x + box.w / 2) * view.k + view.x).toBeLessThanOrEqual(viewport.w);
      expect((box.y - box.h / 2) * view.k + view.y).toBeGreaterThanOrEqual(0);
      expect((box.y + box.h / 2) * view.k + view.y).toBeLessThanOrEqual(viewport.h);
    }
    const small = fitView([{ x: 0, y: 0, ...NODE }], viewport);
    expect(small.k).toBe(1);
  });

  it("takes the shape that shows largest: wide on a wide screen, tall on a phone", () => {
    const wide = fittedStar("planner", ring(12), () => NODE, { w: 1200, h: 600 });
    const tall = fittedStar("planner", ring(12), () => NODE, { w: 390, h: 600 });
    const shape = (laid: Map<string, Box>) => {
      const { x0, y0, x1, y1 } = boundsOf(laid.values());
      return (x1 - x0) / (y1 - y0);
    };
    expect(shape(wide)).toBeGreaterThan(shape(tall));
    for (const viewport of [
      { w: 1200, h: 600 },
      { w: 800, h: 660 },
    ]) {
      const best = fitView(
        fittedStar("planner", ring(12), () => NODE, viewport).values(),
        viewport,
      );
      const plain = fitView(starLayout("planner", ring(12), () => NODE).values(), viewport);
      expect(best.k).toBeGreaterThanOrEqual(plain.k);
    }
  });

  it("on a narrow screen, stays readable and centred on the planner instead of shrinking", () => {
    const laid = starLayout("planner", ring(11), () => NODE, TALL);
    const view = fitView(laid.values(), { w: 390, h: 480 }, 24, 0.7);
    expect(view).toEqual({ k: 0.7, x: 195, y: 240 });
  });
});

describe("links", () => {
  const centre: Box = { x: 0, y: 0, ...NODE };
  const left: Box = { x: -400, y: 100, ...NODE };
  const right: Box = { x: 400, y: 100, ...NODE };

  it("start and end on the borders of their boxes", () => {
    const curve = linkCurve(centre, right, centre, true);
    expect(curve.a.x).toBeGreaterThanOrEqual(NODE.w / 2);
    expect(curve.b.x).toBeLessThanOrEqual(right.x - NODE.w / 2);
  });

  it("between two nodes of the ring, bow away from the centre", () => {
    const curve = linkCurve(left, right, centre, false);
    expect(curve.c.y).toBeGreaterThan(100);
    expect(curvePoint(curve, 0.5).y).toBeGreaterThan(100 + NODE.h / 2);
  });

  it("put the arrowhead past the box of counts, toward where the link goes", () => {
    const pill = { w: 64, h: 20 };
    for (const to of [right, left, { x: 0, y: 300, ...NODE }]) {
      const curve = linkCurve(centre, to, centre, true);
      const middle = curvePoint(curve, 0.5);
      const { at } = arrowOf(curve, pill);
      const inside =
        Math.abs(at.x - middle.x) <= pill.w / 2 && Math.abs(at.y - middle.y) <= pill.h / 2;
      expect(inside).toBe(false);
      expect(Math.hypot(to.x - at.x, to.y - at.y)).toBeLessThan(
        Math.hypot(to.x - middle.x, to.y - middle.y),
      );
    }
  });
});

describe("a small team on a phone", () => {
  it("shows every node inside the screen at the phone's floor, with nothing clipped", () => {
    const viewport = { w: 390, h: 460 };
    const laid = fittedStar("planner", ring(3), () => NODE, viewport);
    const view = fitView(laid.values(), viewport, 24, PHONE_FLOOR);
    for (const box of laid.values()) {
      expect(box.x * view.k + view.x - (box.w / 2) * view.k).toBeGreaterThanOrEqual(0);
      expect(box.x * view.k + view.x + (box.w / 2) * view.k).toBeLessThanOrEqual(viewport.w);
      expect(box.y * view.k + view.y - (box.h / 2) * view.k).toBeGreaterThanOrEqual(0);
      expect(box.y * view.k + view.y + (box.h / 2) * view.k).toBeLessThanOrEqual(viewport.h);
    }
  });
});
