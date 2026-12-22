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

import { memo } from 'react';
import './charts.css';

const W = 116;
const H = 26;
const LAST = 7;

/** What the line shows in words: where it begins, its least and most, and the last. */
export function sparkWords(days: readonly (number | null)[], format: (v: number) => string): string {
  const values = days.filter((v) => v !== null);
  if (!values.length) return 'none';
  const [least, most] = [Math.min(...values), Math.max(...values)];
  return `first ${format(values[0]!)}, least ${format(least)}, most ${format(most)}, last ${format(values.at(-1)!)}`;
}

/**
 * A value by day: the last 7 days in the accent, those before muted. The
 * scale spans a quarter of the value at least, so that noise stays flat. A
 * day without a value is passed over.
 */
export const Spark = memo(function Spark({
  days,
  label,
  format,
}: {
  days: readonly (number | null)[];
  label: string;
  format: (v: number) => string;
}) {
  const points = days.flatMap((v, i) => (v === null ? [] : [{ i, v }]));
  if (points.length < 2) return <span />;
  const values = points.map((p) => p.v);
  const [min, max] = [Math.min(...values), Math.max(...values)];
  const span = Math.max(max - min, max * 0.25) || 1;
  const path = (part: typeof points) =>
    part
      .map(({ i, v }, k) => {
        const x = 2 + (i / (days.length - 1)) * (W - 4);
        const y = H / 2 - ((v - (max + min) / 2) / span) * 20;
        return `${k ? 'L' : 'M'}${x.toFixed(1)} ${y.toFixed(1)}`;
      })
      .join('');
  const split = days.length - LAST;
  const before = points.filter((p) => p.i < split);
  // the last week goes on from the last point before it
  const last = [...before.slice(-1), ...points.filter((p) => p.i >= split)];
  return (
    <svg
      className="spk"
      viewBox={`0 0 ${W} ${H}`}
      preserveAspectRatio="none"
      role="img"
      aria-label={`${label}: ${sparkWords(days, format)}`}
    >
      {before.length > 1 && <path vectorEffect="non-scaling-stroke" d={path(before)} />}
      {last.length > 1 && <path className="n" vectorEffect="non-scaling-stroke" d={path(last)} />}
    </svg>
  );
});
