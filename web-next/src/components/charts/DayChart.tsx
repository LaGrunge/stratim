// Copyright 2026 LaGrunge
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// A value by day: a bar a day in weeks of seven, each week with its sum. A
// part of every bar can be hatched at its top; with a part told apart that
// one stands on the axis and the rest above it. Without an axis it is a low
// chart, the sums under its weeks.
import { memo, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { withModifier } from '../../lib/focus';
import { dayName, dayTitle } from '../../lib/format';
import { WEEK, weeksOf, type Gap, type Week } from '../../lib/model/weeks';
import { Tip } from './Tip';
import './charts.css';

export interface Series {
  name: string;
  values: readonly number[];
}

export interface DayChartProps {
  /** YYYY-MM-DD, the oldest first, whole weeks */
  dates: readonly string[];
  /** the first day counted in full: those before are not drawn */
  counted: number;
  /** why a day after it has no numbers either; not told of one that has */
  gap?: (d: number) => Gap | undefined;
  whole: Series;
  /** the part of the whole at the top of each bar */
  hatched?: Series;
  /** the part told apart */
  part?: Series & { hatched: boolean };
  /** what the hint of a day tells besides */
  also?: Series;
  format: (v: number) => string;
  /** none: a low chart that has only its sums */
  axis?: Axis;
}

export interface Axis {
  /** what the marks are round in, and the least of its multiples they end at */
  unit: number;
  least: number;
  label: (v: number) => string;
}

/** Its measures: with an axis, and low. */
const TALL = { left: 34, top: 28, plot: 122, bar: 24 };
const LOW = { left: 0, top: 0, plot: 58, bar: 18 };
const BOTTOM = 26;
/** The least top of a low chart: one a day is no peak. */
const LOW_TOP = 4;

/** The top of the axis: the least round number of units over the highest day that halves well. */
export function axisTop(max: number, { unit, least }: Pick<Axis, 'unit' | 'least'>): number {
  const v = max / unit;
  for (let step = least; ; step *= 10) for (const k of [1, 2, 3, 4, 5]) if (step * k >= v) return step * k * unit;
}

/** A bar from its foot up, its top corners rounded by r. */
function bar(x: number, foot: number, w: number, h: number, r: number): string {
  const c = Math.max(0, Math.min(r, h / 2, w / 2));
  return `M${x} ${foot}v${c - h}q0 ${-c} ${c} ${-c}h${w - 2 * c}q${c} 0 ${c} ${c}v${h - c}z`;
}

/** The lines of a day: the whole, the part, and what is told besides. */
const linesOf = ({ whole, hatched, part, also, format }: DayChartProps, d: number): [string, string][] => {
  const told = part ?? hatched;
  const lines: [string, string][] = [[whole.name, format(whole.values[d] ?? 0)]];
  if (told) lines.push([told.name, format(told.values[d] ?? 0)]);
  if (also) lines.push([also.name, String(also.values[d] ?? 0)]);
  return lines;
};
const daysOf = (from: string, to: string) => `${dayName(from)} – ${dayName(to)}`;

export function DayChart(p: DayChartProps) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(900);
  const [tip, setTip] = useState<{ d: number; x: number; y: number; keys?: boolean }>();
  useLayoutEffect(() => {
    const el = box.current!;
    const read = () => setWidth(el.clientWidth);
    read();
    const seen = new ResizeObserver(read);
    seen.observe(el);
    return () => seen.disconnect();
  }, []);
  const n = p.dates.length;
  const key = (e: KeyboardEvent) => {
    const step = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
    if (!step || withModifier(e)) return;
    e.preventDefault();
    const d = tip ? Math.min(n - 1, Math.max(0, tip.d + step)) : n - 1;
    const at = box.current!.querySelector(`[data-d="${d}"]`)!.getBoundingClientRect();
    setTip({ d, x: at.right - 8, y: at.top, keys: true });
  };
  return (
    <div
      className="dc"
      ref={box}
      data-testid="day-chart"
      role="group"
      aria-label={`${p.whole.name} by day, ${n} days: Left and Right go over them`}
      tabIndex={0}
      onKeyDown={key}
      onBlur={() => setTip(undefined)}
      onPointerMove={(e) => {
        const d = (e.target as Element).closest('g.dy')?.getAttribute('data-d');
        setTip(d ? { d: Number(d), x: e.clientX, y: e.clientY } : undefined);
      }}
      onPointerLeave={() => setTip(undefined)}
    >
      <Bars {...p} width={width} on={tip?.keys ? tip.d : undefined} />
      {tip && tip.d < n && (
        <Tip
          x={tip.x}
          y={tip.y}
          head={dayTitle(p.dates[tip.d]!)}
          lines={gapOf(p, tip.d) ? undefined : linesOf(p, tip.d)}
        >
          {capital(gapOf(p, tip.d)?.words)}
        </Tip>
      )}
      <span className="vh" role="status">
        {tip?.keys && tip.d < n && dayWords(p, tip.d)}
      </span>
      <DayTable {...p} />
    </div>
  );
}

/** Why a day has no numbers, if it has none. */
const gapOf = (p: Pick<DayChartProps, 'counted' | 'gap'>, d: number): Gap | undefined =>
  d < p.counted ? { words: 'not counted in full' } : p.gap?.(d);
const capital = (s: string | undefined) => s && s[0]!.toUpperCase() + s.slice(1);

const dayWords = (p: DayChartProps, d: number) =>
  `${dayTitle(p.dates[d]!)}: ` +
  (gapOf(p, d)?.words ??
    linesOf(p, d)
      .map(([name, v]) => `${name} ${v}`)
      .join(', '));

const Bars = memo(function Bars({
  dates,
  counted,
  gap: gapFor,
  whole,
  hatched,
  part,
  format,
  axis,
  width,
  on,
}: DayChartProps & { width: number; on?: number }) {
  const hatch = 'hatch' + useId().replace(/\W/g, '');
  const n = dates.length;
  const { left: LEFT, top: TOP, plot: PLOT, bar: BAR } = axis ? TALL : LOW;
  const H = TOP + PLOT + BOTTOM;
  const weeks = useMemo(
    () =>
      weeksOf(part?.values ?? whole.values, counted).map((k) => {
        // a week has a sum when a day of it has a number
        const from = k.first + WEEK - k.days;
        const some = !gapFor || Array.from({ length: k.days }, (_, i) => from + i).some((d) => !gapFor(d));
        return some ? k : { ...k, days: 0, sum: 0 };
      }),
    [part?.values, whole.values, counted, gapFor],
  );
  // more weeks stand closer, and under each only its first day
  const many = weeks.length > 4;
  const gap = many ? 12 : 22;
  const slot = (width - LEFT - gap * (weeks.length - 1)) / n;
  const w = Math.max(1, Math.min(BAR, slot - 2));
  const left = (d: number) => LEFT + d * slot + Math.floor(d / WEEK) * gap;
  const inset = (slot - w) / 2;
  const most = Math.max(...whole.values.slice(counted), 1);
  const top = axis ? axisTop(most, axis) : Math.max(most, LOW_TOP);
  const px = (v: number) => (PLOT * v) / top;
  const foot = TOP + PLOT;
  const last = n - WEEK;
  return (
    <svg viewBox={`0 0 ${width} ${H}`} height={H} aria-hidden="true">
      <defs>
        <pattern id={hatch} width="4" height="4" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
          <rect width="1.5" height="4" fill="var(--ink2)" />
        </pattern>
      </defs>
      {axis &&
        [0, top / 2, top].map((v) => (
          <g key={v}>
            <line className="gl" x1={LEFT} x2={width} y1={foot - px(v)} y2={foot - px(v)} />
            <text x={LEFT - 10} y={foot - px(v) + 4} textAnchor="end">
              {axis.label(v)}
            </text>
          </g>
        ))}
      {weeks.map((k) => {
        const at = { dates, week: k, last: k.first === last, format };
        return axis ? (
          <Over key={k.first} {...at} x={left(k.first) + inset} foot={H - 6} brief={many || slot * WEEK < 110} />
        ) : (
          <Under key={k.first} {...at} x={left(k.first)} room={slot * WEEK} foot={foot} />
        );
      })}
      {dates.map((date, d) => {
        const none = gapOf({ counted, gap: gapFor }, d);
        const at: BarProps = {
          x: left(d) + inset,
          w,
          foot,
          whole: !none ? px(whole.values[d] ?? 0) : 0,
          now: d >= last ? 'now' : 'past',
          hatch: `url(#${hatch})`,
        };
        return (
          <g key={date} className={'dy' + (d === on ? ' on' : '')} data-d={d}>
            <rect className="hit" x={left(d)} y={TOP} width={slot} height={PLOT} />
            {none ? (
              !none.idle && <rect className="none" x={at.x} y={foot - 3} width={w} height={3} rx={1} />
            ) : part ? (
              <Parted {...at} part={px(part.values[d] ?? 0)} hatched={part.hatched} />
            ) : (
              <Whole {...at} hatched={px(hatched?.values[d] ?? 0)} />
            )}
          </g>
        );
      })}
    </svg>
  );
});

interface CaptionProps {
  dates: readonly string[];
  week: Week;
  /** the last week of all */
  last: boolean;
  format: (v: number) => string;
  x: number;
  foot: number;
}
const ofDays = (k: Week) => (k.days && k.days < WEEK ? `in ${k.days}d` : '');

/** The sum of a week over it, and its days under it: with an axis. */
function Over({ dates, week: k, last, format, x, foot, brief }: CaptionProps & { brief: boolean }) {
  const part = ofDays(k);
  // 49h/3d where it is narrow
  const words = brief ? part.replace('in ', '/') : part || (k.days && last ? 'last 7 days' : '');
  return (
    <g>
      <text className="w" x={x} y="14">
        {k.days ? <tspan>{format(k.sum)}</tspan> : brief ? '–' : 'not counted'}
        {words && (brief ? '' : ' ') + words}
      </text>
      <text x={x} y={foot}>
        {brief ? dayName(dates[k.first]!) : daysOf(dates[k.first]!, dates[k.first + WEEK - 1]!)}
      </text>
    </g>
  );
}

/** The sum of a week under it: of a narrow week no more than that; of the last one, that it is. */
function Under({ dates, week: k, last, format, x, foot, room }: CaptionProps & { room: number }) {
  const from = dates[k.first]!;
  const words =
    ofDays(k) ||
    (last ? 'last 7 days' : room > 125 ? daysOf(from, dates[k.first + WEEK - 1]!) : 'from ' + dayName(from));
  return (
    <g>
      <line className="gl" x1={x} x2={x + room} y1={foot + 0.5} y2={foot + 0.5} />
      <text className="w" x={x} y={foot + BOTTOM - 6}>
        {k.days ? <tspan>{format(k.sum)}</tspan> : '–'}
        {k.days > 0 && room > 100 && (
          <tspan className="of" dx="7">
            {words}
          </tspan>
        )}
      </text>
    </g>
  );
}

interface BarProps {
  x: number;
  w: number;
  foot: number;
  whole: number;
  now: string;
  /** the fill of a hatched part */
  hatch: string;
}

/** A part under 3 px is not told apart: it would be all border. */
const TOLD = 3;

function Whole({ x, w, foot, whole, hatched, now, hatch }: BarProps & { hatched: number }) {
  if (whole < 0.5) return null;
  if (hatched <= TOLD) return <path className={now} d={bar(x, foot, w, whole, 4)} />;
  const kept = whole - hatched;
  return (
    <>
      {kept > 1 && <path className={now} d={bar(x, foot, w, kept - 1, 0)} />}
      <path className="hx" fill={hatch} d={bar(x + 0.5, foot - kept - 1.5, Math.max(1, w - 1), hatched - 1, 3)} />
    </>
  );
}

function Parted({ x, w, foot, whole, part, hatched, now, hatch }: BarProps & { part: number; hatched: boolean }) {
  const rest = whole - part - (part > 0.5 ? 2 : 0);
  return (
    <>
      {part > 0.5 &&
        (hatched ? (
          <path
            className="hx on"
            fill={hatch}
            d={bar(x + 0.5, foot - 0.5, Math.max(1, w - 1), Math.max(0.5, part - 1), 3)}
          />
        ) : (
          <path className={now} d={bar(x, foot, w, part, 3)} />
        ))}
      {rest > 0.5 && <path className="rest" d={bar(x, foot - (whole - rest), w, rest, 4)} />}
    </>
  );
}

/** The same numbers for a screen reader. */
const DayTable = memo(function DayTable(p: DayChartProps) {
  const heads = linesOf(p, 0).map(([name]) => name);
  return (
    // hidden by a box around it: the caption is outside of the box of its table
    <div className="vh">
      <table>
        <caption>{p.whole.name} by day</caption>
        <thead>
          <tr>
            <th>Day</th>
            {heads.map((h) => (
              <th key={h}>{h}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {p.dates.map((date, d) => (
            <tr key={date}>
              <th>{dayName(date)}</th>
              {gapOf(p, d) ? (
                <td colSpan={heads.length}>{gapOf(p, d)?.words}</td>
              ) : (
                linesOf(p, d).map(([name, v]) => <td key={name}>{v}</td>)
              )}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
});
