// The usage chart: one bar per bucket of the range, stacked by group. Hand-made SVG, no chart
// library. The scale and stacking are `stack` in usageModel.ts; this file only draws them.
import type { UsageSeries } from "@calin/client/gen/UsageSeries";
import { createMemo, createSignal, For, onSettled, Show } from "solid-js";
import type { UsageMeasure } from "../../app/address";
import { Segmented } from "../../ui/Segmented";
import { dateLabel, formatMeasure, stack } from "./usageModel";

const PLOT_HEIGHT = 200;
const LEFT = 48;
const RIGHT = 8;
const TOP = 8;
const BOTTOM = 28;
/** The narrowest a bucket gets, in px: a longer range makes the chart scroll inside its box. */
const MIN_PITCH = 12;
const MAX_BAR = 40;
/** Room between two date labels, in px. */
const LABEL_GAP = 64;
const TOOLTIP_WIDTH = 200;
const MEASURES = [
  { value: "cost", label: "Cost" },
  { value: "tokens", label: "Tokens" },
] as const;

/** The colour of the n-th named group; "Other" is grey, and a chart of one group is the accent. */
export function seriesColor(series: UsageSeries, index: number): string {
  const key = series.keys[index];
  if (key?.other === true) return "var(--c-series-other)";
  return series.keys.length === 1 ? "var(--c-accent)" : `var(--c-series-${(index % 6) + 1})`;
}

export function UsageChart(props: {
  series: UsageSeries;
  costAvailable: boolean;
  counterResets: number;
  measure: UsageMeasure;
  onMeasure: (measure: UsageMeasure) => void;
  /** What the bars add up, for the title and the text alternative. */
  noun: string;
}) {
  const [frameWidth, setFrameWidth] = createSignal(640);
  const [active, setActive] = createSignal<number | undefined>();
  let frame: HTMLDivElement | undefined;
  onSettled(() => {
    if (frame === undefined || typeof ResizeObserver === "undefined") return;
    const element = frame;
    const read = () => element.clientWidth > 0 && setFrameWidth(element.clientWidth);
    read();
    const observer = new ResizeObserver(read);
    observer.observe(element);
    return () => observer.disconnect();
  });

  const count = () => props.series.points.length;
  const width = () => Math.max(frameWidth(), LEFT + RIGHT + count() * MIN_PITCH);
  const pitch = () => (width() - LEFT - RIGHT) / Math.max(1, count());
  const barWidth = () => Math.min(MAX_BAR, pitch() * 0.7);
  const stacked = createMemo(() => stack(props.series, props.measure, PLOT_HEIGHT));
  const total = () => stacked().bars.reduce((sum, bar) => sum + bar.total, 0);
  const every = () => Math.max(1, Math.ceil(LABEL_GAP / pitch()));
  const bucket = () => props.series.bucket;
  const labelOf = (key: string) => props.series.keys.find((one) => one.key === key)?.label ?? key;
  const colorOf = (key: string) =>
    seriesColor(
      props.series,
      props.series.keys.findIndex((one) => one.key === key),
    );
  const summary = () => {
    const bars = stacked().bars;
    const first = bars[0];
    const last = bars[bars.length - 1];
    if (first === undefined || last === undefined || total() === 0) return "Nothing used";
    const tallest = bars.reduce((best, bar) => (bar.total > best.total ? bar : best), first);
    return (
      `${props.measure === "cost" ? "Cost" : "Tokens"} per ${props.noun}, ` +
      `${dateLabel(first.date, bucket())} to ${dateLabel(last.date, bucket())}: ` +
      `${formatMeasure(total(), props.measure)} in total, most on ` +
      `${dateLabel(tallest.date, bucket(), true)} (${formatMeasure(tallest.total, props.measure)})`
    );
  };
  const center = (index: number) => LEFT + (index + 0.5) * pitch();

  return (
    <div class="flex flex-col gap-3 p-4">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <h2 class="m-0 text-title font-semibold">
          {props.measure === "cost" ? "Cost" : "Tokens"} per {props.noun}
        </h2>
        <Show
          when={props.costAvailable}
          fallback={
            <span class="text-small text-muted">
              {props.counterResets > 0
                ? "A counter reset makes the total cost uncertain."
                : "Pricing is missing for some usage, even if the provider reports zero."}
            </span>
          }
        >
          <Segmented
            label="Measure"
            options={MEASURES}
            value={props.measure}
            onChange={props.onMeasure}
          />
        </Show>
      </div>
      <Show when={props.series.keys.length > 1}>
        <ul aria-label="Legend" class="m-0 flex list-none flex-wrap gap-x-4 gap-y-1 p-0 text-small">
          <For each={props.series.keys}>
            {(key, index) => (
              <li class="flex items-center gap-2 text-muted">
                <span
                  aria-hidden="true"
                  class="size-3 flex-none rounded-small"
                  style={{ background: seriesColor(props.series, index()) }}
                />
                <span class="min-w-0 break-words">{key.label}</span>
              </li>
            )}
          </For>
        </ul>
      </Show>
      <div ref={(element) => (frame = element)} class="overflow-x-auto">
        <div class="relative" style={{ width: `${width()}px` }}>
          <svg
            role="img"
            data-chart=""
            aria-label={summary()}
            width={width()}
            height={PLOT_HEIGHT + TOP + BOTTOM}
            viewBox={`0 0 ${width()} ${PLOT_HEIGHT + TOP + BOTTOM}`}
            class="block"
          >
            <g transform={`translate(0 ${TOP})`}>
              <For each={stacked().ticks}>
                {(tick) => (
                  <g>
                    <line
                      x1={LEFT}
                      x2={width() - RIGHT}
                      y1={tick.y}
                      y2={tick.y}
                      stroke="var(--c-divider)"
                      stroke-width="1"
                    />
                    <text
                      x={LEFT - 8}
                      y={tick.y}
                      text-anchor="end"
                      dominant-baseline="middle"
                      fill="var(--c-muted)"
                      font-size="11"
                    >
                      {tick.label}
                    </text>
                  </g>
                )}
              </For>
              <For each={stacked().bars}>
                {(bar, index) => (
                  <g>
                    <Show when={active() === index()}>
                      <rect
                        x={LEFT + index() * pitch()}
                        y={0}
                        width={pitch()}
                        height={PLOT_HEIGHT}
                        fill="var(--c-selected)"
                      />
                    </Show>
                    <For each={bar.segments}>
                      {(segment) => (
                        <rect
                          data-key={segment.key}
                          x={center(index()) - barWidth() / 2}
                          y={segment.y}
                          width={barWidth()}
                          height={segment.height}
                          fill={colorOf(segment.key)}
                          stroke="var(--c-card)"
                          stroke-width="1"
                        />
                      )}
                    </For>
                    <Show when={index() % every() === 0}>
                      <text
                        x={center(index())}
                        y={PLOT_HEIGHT + 18}
                        text-anchor="middle"
                        fill="var(--c-muted)"
                        font-size="11"
                      >
                        {dateLabel(bar.date, bucket())}
                      </text>
                    </Show>
                    {/* The whole column answers a pointer or the keyboard, thin bars included. */}
                    <rect
                      tabindex="0"
                      data-bar={bar.date}
                      aria-label={`${dateLabel(bar.date, bucket(), true)}: ${formatMeasure(bar.total, props.measure)}`}
                      x={LEFT + index() * pitch()}
                      y={0}
                      width={pitch()}
                      height={PLOT_HEIGHT}
                      fill="transparent"
                      onPointerEnter={() => setActive(index())}
                      onPointerLeave={() => setActive(undefined)}
                      onFocus={() => setActive(index())}
                      onBlur={() => setActive(undefined)}
                    />
                  </g>
                )}
              </For>
            </g>
          </svg>
          <Show when={active() !== undefined ? stacked().bars[active() as number] : undefined}>
            {(bar) => (
              <div
                role="tooltip"
                class="pointer-events-none absolute z-10 rounded-box border border-line bg-raised px-3 py-2 text-label shadow-raised"
                style={{
                  top: `${TOP}px`,
                  width: `${TOOLTIP_WIDTH}px`,
                  left: `${Math.max(0, Math.min(width() - TOOLTIP_WIDTH, center(active() ?? 0) - TOOLTIP_WIDTH / 2))}px`,
                }}
              >
                <div class="font-semibold">{dateLabel(bar().date, bucket(), true)}</div>
                <For each={[...bar().segments].reverse()}>
                  {(segment) => (
                    <div class="flex items-center gap-2">
                      <span
                        aria-hidden="true"
                        class="size-2 flex-none rounded-small"
                        style={{ background: colorOf(segment.key) }}
                      />
                      <span class="min-w-0 flex-1 truncate text-muted">{labelOf(segment.key)}</span>
                      <span>{formatMeasure(segment.value, props.measure)}</span>
                    </div>
                  )}
                </For>
                <div class="mt-1 flex justify-between border-t border-line pt-1 font-semibold">
                  <span>Total</span>
                  <span>{formatMeasure(bar().total, props.measure)}</span>
                </div>
              </div>
            )}
          </Show>
        </div>
      </div>
    </div>
  );
}
