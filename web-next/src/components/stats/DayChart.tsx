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

// Agent time by day: a bar a day in weeks of seven, each week with its sum.
// The superseded part is hatched; with a part chosen (a row of the list, or
// the superseded time) that part stands on the axis and the rest above it.
import { memo, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { dayName, hours, weekday, weeksOf } from '../../lib/model/stats';

export interface DayChartProps {
  dates: readonly string[];
  /** the first day counted in full: those before are not drawn */
  counted: number;
  agent: readonly number[];
  superseded: readonly number[];
  pipelines: readonly number[];
  /** the part told apart, with its name */
  part?: { name: string; s: readonly number[]; superseded: boolean };
}

const H = 176;
const LEFT = 34;
const TOP = 28;
const BOTTOM = 26;
const PLOT = H - TOP - BOTTOM;
const HOUR = 3600;

/** The top of the axis: the least round number of hours over the highest day that halves well. */
export function axisTop(max: number): number {
  const h = max / HOUR;
  for (let unit = 0.2; ; unit *= 10) for (const k of [1, 2, 3, 4, 5]) if (unit * k >= h) return unit * k * HOUR;
}
const axisLabel = (s: number) => (s ? `${Number((s / HOUR).toFixed(2))}h` : '0');

/** A bar from its foot up, its top corners rounded by r. */
function bar(x: number, foot: number, w: number, h: number, r: number): string {
  const c = Math.max(0, Math.min(r, h / 2, w / 2));
  return `M${x} ${foot}v${c - h}q0 ${-c} ${c} ${-c}h${w - 2 * c}q${c} 0 ${c} ${c}v${h - c}z`;
}

export function DayChart(p: DayChartProps) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(900);
  const [tip, setTip] = useState<{ d: number; x: number; y: number }>();
  useLayoutEffect(() => {
    const el = box.current!;
    const read = () => setWidth(el.clientWidth);
    read();
    const seen = new ResizeObserver(read);
    seen.observe(el);
    return () => seen.disconnect();
  }, []);
  return (
    <div
      className="ch"
      ref={box}
      data-testid="day-chart"
      onPointerMove={(e) => {
        const d = (e.target as Element).closest('g.dy')?.getAttribute('data-d');
        setTip(d ? { d: Number(d), x: e.clientX, y: e.clientY } : undefined);
      }}
      onPointerLeave={() => setTip(undefined)}
    >
      <Bars {...p} width={width} />
      {tip && <Tip {...p} {...tip} />}
      <DayTable {...p} />
    </div>
  );
}

const Bars = memo(function Bars({ dates, counted, agent, superseded, part, width }: DayChartProps & { width: number }) {
  const n = dates.length;
  const weeks = useMemo(() => weeksOf(part?.s ?? agent, counted), [part?.s, agent, counted]);
  // more weeks stand closer, and under each only its first day
  const many = weeks.length > 4;
  const gap = many ? 12 : 22;
  const slot = (width - LEFT - gap * (weeks.length - 1)) / n;
  const w = Math.max(1, Math.min(24, slot - 2));
  const left = (d: number) => LEFT + d * slot + Math.floor(d / 7) * gap;
  const inset = (slot - w) / 2;
  const top = axisTop(Math.max(...agent.slice(counted), 1));
  const px = (s: number) => (PLOT * s) / top;
  const foot = TOP + PLOT;
  const last = n - 7;
  return (
    <svg viewBox={`0 0 ${width} ${H}`} height={H} role="img" aria-label={`Agent time by day, ${n} days`}>
      <defs>
        <pattern id="st-hatch" width="4" height="4" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
          <rect width="1.5" height="4" fill="var(--ink2)" />
        </pattern>
      </defs>
      {[0, top / 2, top].map((v) => (
        <g key={v}>
          <line className="gl" x1={LEFT} x2={width} y1={foot - px(v)} y2={foot - px(v)} />
          <text x={LEFT - 10} y={foot - px(v) + 4} textAnchor="end">
            {axisLabel(v)}
          </text>
        </g>
      ))}
      {weeks.map((k) => {
        const x = left(k.first) + inset;
        const words = k.days === 7 ? (k.first === last && !many ? 'last 7 days' : '') : k.days ? `in ${k.days}d` : '';
        return (
          <g key={k.first}>
            <text className="w" x={x} y="14">
              {k.days ? <tspan>{hours(k.s)}</tspan> : 'not counted'}
              {words && ' ' + words}
            </text>
            <text x={x} y={H - 6}>
              {dayName(dates[k.first]!)}
              {!many && ` – ${dayName(dates[k.first + 6]!)}`}
            </text>
          </g>
        );
      })}
      {dates.map((date, d) => {
        const x = left(d) + inset;
        const whole = d >= counted ? px(agent[d] ?? 0) : 0;
        const now = d >= last ? 'now' : 'past';
        return (
          <g key={date} className="dy" data-d={d}>
            <rect className="hit" x={left(d)} y={TOP} width={slot} height={PLOT} />
            {d < counted ? (
              <rect className="none" x={x} y={foot - 3} width={w} height={3} rx={1} />
            ) : part ? (
              <Parted
                x={x}
                w={w}
                foot={foot}
                whole={whole}
                part={px(part.s[d] ?? 0)}
                hatched={part.superseded}
                now={now}
              />
            ) : (
              <Whole x={x} w={w} foot={foot} whole={whole} superseded={px(superseded[d] ?? 0)} now={now} />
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
}

/** A part under 3 px is not told apart: it would be all border. */
const TOLD = 3;

function Whole({ x, w, foot, whole, superseded, now }: BarProps & { superseded: number }) {
  if (whole < 0.5) return null;
  if (superseded <= TOLD) return <path className={now} d={bar(x, foot, w, whole, 4)} />;
  const kept = whole - superseded;
  return (
    <>
      {kept > 1 && <path className={now} d={bar(x, foot, w, kept - 1, 0)} />}
      <path className="hx" d={bar(x + 0.5, foot - kept - 1.5, Math.max(1, w - 1), superseded - 1, 3)} />
    </>
  );
}

function Parted({ x, w, foot, whole, part, hatched, now }: BarProps & { part: number; hatched: boolean }) {
  const rest = whole - part - (part > 0.5 ? 2 : 0);
  return (
    <>
      {part > 0.5 &&
        (hatched ? (
          <path className="hx on" d={bar(x + 0.5, foot - 0.5, Math.max(1, w - 1), Math.max(0.5, part - 1), 3)} />
        ) : (
          <path className={now} d={bar(x, foot, w, part, 3)} />
        ))}
      {rest > 0.5 && <path className="rest" d={bar(x, foot - (whole - rest), w, rest, 4)} />}
    </>
  );
}

function Tip({
  dates,
  counted,
  agent,
  superseded,
  pipelines,
  part,
  d,
  x,
  y,
}: DayChartProps & { d: number; x: number; y: number }) {
  const date = dates[d]!;
  return (
    <div className="st-tip" style={{ left: Math.min(window.innerWidth - 250, x + 14), top: y + 14 }}>
      <div className="hd">
        {weekday(date)}, {dayName(date)}
      </div>
      {d < counted ? (
        <div>Not counted in full</div>
      ) : (
        <>
          <div>
            <span>Agent time</span>
            <b>{hours(agent[d] ?? 0)}</b>
          </div>
          <div>
            <span className="nm">{part?.name ?? 'Superseded'}</span>
            <b>{hours((part?.s ?? superseded)[d] ?? 0)}</b>
          </div>
          <div>
            <span>Pipelines</span>
            <b>{pipelines[d] ?? 0}</b>
          </div>
        </>
      )}
    </div>
  );
}

/** The same numbers for a screen reader. */
const DayTable = memo(function DayTable({ dates, counted, agent, superseded, pipelines, part }: DayChartProps) {
  return (
    <table className="vh">
      <caption>Agent time by day</caption>
      <thead>
        <tr>
          <th>Day</th>
          <th>Agent time</th>
          <th>{part?.name ?? 'Superseded'}</th>
          <th>Pipelines</th>
        </tr>
      </thead>
      <tbody>
        {dates.map((date, d) => (
          <tr key={date}>
            <th>{dayName(date)}</th>
            {d < counted ? (
              <td colSpan={3}>not counted in full</td>
            ) : (
              <>
                <td>{hours(agent[d] ?? 0)}</td>
                <td>{hours((part?.s ?? superseded)[d] ?? 0)}</td>
                <td>{pipelines[d] ?? 0}</td>
              </>
            )}
          </tr>
        ))}
      </tbody>
    </table>
  );
});
