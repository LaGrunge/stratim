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
// one stands on the axis and the rest above it.
import { memo, useId, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { withModifier } from '../../lib/focus';
import { dayName, weekday } from '../../lib/format';
import { WEEK, weeksOf } from '../../lib/model/weeks';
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
  whole: Series;
  /** the part of the whole at the top of each bar */
  hatched: Series;
  /** the part told apart */
  part?: Series & { hatched: boolean };
  /** what the hint of a day tells besides */
  also?: Series;
  format: (v: number) => string;
  axis: Axis;
}

export interface Axis {
  /** what the marks are round in, and the least of its multiples they end at */
  unit: number;
  least: number;
  label: (v: number) => string;
}

const H = 176;
const LEFT = 34;
const TOP = 28;
const BOTTOM = 26;
const PLOT = H - TOP - BOTTOM;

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
const linesOf = ({ whole, hatched, part, also, format }: DayChartProps, d: number): [string, string][] => [
  [whole.name, format(whole.values[d] ?? 0)],
  [(part ?? hatched).name, format((part ?? hatched).values[d] ?? 0)],
  ...(also ? [[also.name, String(also.values[d] ?? 0)] as [string, string]] : []),
];
const dayTitle = (date: string) => `${weekday(date)}, ${dayName(date)}`;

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
      {tip && tip.d < n && <Tip {...p} {...tip} />}
      <span className="vh" role="status">
        {tip?.keys && tip.d < n && dayWords(p, tip.d)}
      </span>
      <DayTable {...p} />
    </div>
  );
}

const dayWords = (p: DayChartProps, d: number) =>
  `${dayTitle(p.dates[d]!)}: ` +
  (d < p.counted
    ? 'not counted in full'
    : linesOf(p, d)
        .map(([name, v]) => `${name} ${v}`)
        .join(', '));

const Bars = memo(function Bars({
  dates,
  counted,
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
  const weeks = useMemo(() => weeksOf(part?.values ?? whole.values, counted), [part?.values, whole.values, counted]);
  // more weeks stand closer, and under each only its first day
  const many = weeks.length > 4;
  const gap = many ? 12 : 22;
  const slot = (width - LEFT - gap * (weeks.length - 1)) / n;
  const w = Math.max(1, Math.min(24, slot - 2));
  const left = (d: number) => LEFT + d * slot + Math.floor(d / WEEK) * gap;
  const inset = (slot - w) / 2;
  const top = axisTop(Math.max(...whole.values.slice(counted), 1), axis);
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
      {[0, top / 2, top].map((v) => (
        <g key={v}>
          <line className="gl" x1={LEFT} x2={width} y1={foot - px(v)} y2={foot - px(v)} />
          <text x={LEFT - 10} y={foot - px(v) + 4} textAnchor="end">
            {axis.label(v)}
          </text>
        </g>
      ))}
      {weeks.map((k) => {
        const x = left(k.first) + inset;
        const words =
          k.days === WEEK ? (k.first === last && !many ? 'last 7 days' : '') : k.days ? `in ${k.days}d` : '';
        return (
          <g key={k.first}>
            <text className="w" x={x} y="14">
              {k.days ? <tspan>{format(k.sum)}</tspan> : 'not counted'}
              {words && ' ' + words}
            </text>
            <text x={x} y={H - 6}>
              {dayName(dates[k.first]!)}
              {!many && ` – ${dayName(dates[k.first + WEEK - 1]!)}`}
            </text>
          </g>
        );
      })}
      {dates.map((date, d) => {
        const at: BarProps = {
          x: left(d) + inset,
          w,
          foot,
          whole: d >= counted ? px(whole.values[d] ?? 0) : 0,
          now: d >= last ? 'now' : 'past',
          hatch: `url(#${hatch})`,
        };
        return (
          <g key={date} className={'dy' + (d === on ? ' on' : '')} data-d={d}>
            <rect className="hit" x={left(d)} y={TOP} width={slot} height={PLOT} />
            {d < counted ? (
              <rect className="none" x={at.x} y={foot - 3} width={w} height={3} rx={1} />
            ) : part ? (
              <Parted {...at} part={px(part.values[d] ?? 0)} hatched={part.hatched} />
            ) : (
              <Whole {...at} hatched={px(hatched.values[d] ?? 0)} />
            )}
          </g>
        );
      })}
    </svg>
  );
});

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

function Tip({ d, x, y, ...p }: DayChartProps & { d: number; x: number; y: number }) {
  return (
    <div className="dc-tip" aria-hidden="true" style={{ left: Math.min(window.innerWidth - 250, x + 14), top: y + 14 }}>
      <div className="hd">{dayTitle(p.dates[d]!)}</div>
      {d < p.counted ? (
        <div>Not counted in full</div>
      ) : (
        linesOf(p, d).map(([name, v]) => (
          <div key={name}>
            <span className="nm">{name}</span>
            <b>{v}</b>
          </div>
        ))
      )}
    </div>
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
              {d < p.counted ? (
                <td colSpan={heads.length}>not counted in full</td>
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
