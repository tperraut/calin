// The Flow graph laid out: each node's box, each link's curve and arrowhead, and one box of
// counts per pair of nodes. Pure, from the team model and the measured node sizes.
import {
  arrowOf,
  lanes,
  linkCurve,
  fittedStar,
  curvePoint,
  type Box,
  type Curve,
  type Point,
  type Size,
} from "./layout";
import { LINK_KINDS, USER, type FlowModel, type LinkKind } from "./team";

export type SceneLink = {
  key: string;
  kind: LinkKind;
  count: number;
  curve: Curve;
  arrow: { at: Point; angle: number };
};

/** The counts of the links between two nodes, in the middle of their line. */
export type ScenePill = {
  key: string;
  at: Point;
  counts: { kind: LinkKind; count: number; from: string; to: string }[];
};

export type Scene = { boxes: Map<string, Box>; links: SceneLink[]; pills: ScenePill[] };

/** A node's size before the page measured it. */
export const GUESSED_SIZE: Size = { w: 192, h: 96 };

/** About what a box of `entries` counts takes (ScenePill draws it). */
export const pillSize = (entries: number): Size => ({ w: 16 + 24 * entries, h: 20 });

const reversed = (curve: Curve): Curve => ({ a: curve.b, c: curve.c, b: curve.a });

/** Lays the team out: the planner in the centre, "You" at the top of the ring, then the others. */
export function flowScene(
  model: FlowModel,
  sizeOf: (id: string) => Size | undefined,
  /** The room the graph shows in: the star takes the shape that fits it best. */
  viewport?: Size,
): Scene {
  const centre = model.agents.find((agent) => agent.centre);
  if (centre === undefined) return { boxes: new Map(), links: [], pills: [] };
  const ring = [USER, ...model.agents.filter((agent) => !agent.centre).map((agent) => agent.id)];
  const boxes = fittedStar(centre.id, ring, (id) => sizeOf(id) ?? GUESSED_SIZE, viewport);
  const middle = boxes.get(centre.id) ?? { x: 0, y: 0 };

  // Links grouped by the pair of nodes they join, whichever way they go.
  const pairs = new Map<string, { p: string; q: string; links: FlowModel["links"] }>();
  for (const link of model.links) {
    const [p, q] = link.from < link.to ? [link.from, link.to] : [link.to, link.from];
    const key = `${p}|${q}`;
    const pair = pairs.get(key) ?? { p, q, links: [] };
    pair.links.push(link);
    pairs.set(key, pair);
  }

  const links: SceneLink[] = [];
  const pills: ScenePill[] = [];
  for (const [key, pair] of pairs) {
    const from = boxes.get(pair.p);
    const to = boxes.get(pair.q);
    if (from === undefined || to === undefined) continue;
    const straight = pair.p === centre.id || pair.q === centre.id;
    const ordered = [...pair.links].sort(
      (a, b) =>
        Number(a.from !== pair.p) - Number(b.from !== pair.p) ||
        LINK_KINDS.indexOf(a.kind) - LINK_KINDS.indexOf(b.kind),
    );
    const sideways = lanes(ordered.length);
    ordered.forEach((link, index) => {
      const forward = linkCurve(from, to, middle, straight, sideways[index]);
      const curve = link.from === pair.p ? forward : reversed(forward);
      links.push({
        key: `${link.kind}:${link.from}:${link.to}`,
        kind: link.kind,
        count: link.count,
        curve,
        arrow: arrowOf(curve, pillSize(ordered.length)),
      });
    });
    pills.push({
      key,
      at: curvePoint(linkCurve(from, to, middle, straight), 0.5),
      counts: ordered.map((link) => ({
        kind: link.kind,
        count: link.count,
        from: link.from,
        to: link.to,
      })),
    });
  }
  return { boxes, links, pills };
}
