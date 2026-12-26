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

// The flaky steps by days: a number in a cell says what its color does. A
// step is one button: Left and Right choose a day of it, Enter opens the
// failures of that day, or the step when none is chosen.
import { memo, useMemo, useState, type KeyboardEvent, type MouseEvent } from 'react';
import { withModifier } from '../../lib/focus';
import { dayName, dayTitle, weekday } from '../../lib/format';
import { cellOf, percent, type Cell, type Step } from '../../lib/model/flakes';
import { WEEK } from '../../lib/model/weeks';
import { Glyph } from '../glyphs';
import { StepName, stepSaid, type StepsProps } from './Ranking';
import { cellAt, CellTips } from './CellTips';
import './HeatMap.css';

export function HeatMap({ steps, dates, counted, open, now, onOpen }: StepsProps) {
  // the day the keys are on, by its date: other days may be drawn; it stays while they go over the steps
  const [date, setDate] = useState<string>();
  const [on, setOn] = useState<number>();
  const n = dates.length;
  const at = date === undefined ? -1 : dates.indexOf(date);
  const day = at < 0 ? undefined : at;
  const weeks = useMemo(() => Array.from({ length: n / WEEK }, (_, i) => i * WEEK), [n]);
  const looks = useMemo(
    () => new Set(steps.flatMap((s) => dates.map((_, d) => cellOf(s, d, counted).look))),
    [steps, dates, counted],
  );
  const labels = useMemo(() => steps.map((s) => `${stepSaid(s, now)}. Left and Right go over the days`), [steps, now]);
  // of the box, not of each row: a row is drawn again only when it changes
  const rowOf = (e: { target: EventTarget }) => {
    const id = (e.target as Element).closest<HTMLElement>('[data-row]')?.dataset.row;
    return id === undefined ? undefined : Number(id);
  };
  const key = (e: KeyboardEvent) => {
    const by = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
    if (!by || withModifier(e) || rowOf(e) === undefined) return;
    e.preventDefault();
    // past an end no day is chosen
    setDate(day === undefined ? dates.at(by < 0 ? -1 : 0) : dates[day + by]);
  };
  const click = (e: MouseEvent) => {
    const id = rowOf(e);
    if (id === undefined) return;
    // detail 0: a key, not a click
    const d = e.detail ? cellAt(e.target)?.d : day;
    if (d !== undefined) onOpen(id, dates[d]);
    else onOpen(id === open ? undefined : id);
  };
  const focused = steps.find((s) => s.id === on);
  return (
    <CellTips
      steps={steps}
      dates={dates}
      counted={counted}
      className={'card hm' + (weeks.length > 4 ? ' many' : '')}
      data-testid="heat-map"
      onKeyDown={key}
      onClick={click}
      onFocus={(e) => setOn(rowOf(e))}
      onBlur={() => setOn(undefined)}
    >
      <Head dates={dates} weeks={weeks} />
      {steps.map((s, i) => (
        <Row
          key={s.id}
          s={s}
          dates={dates}
          weeks={weeks}
          counted={counted}
          open={s.id === open}
          at={s.id === on ? day : undefined}
          label={labels[i]!}
        />
      ))}
      <Legend looks={looks} />
      <span className="vh" role="status">
        {focused && day !== undefined && `${dayTitle(dates[day]!)}: ${cellOf(focused, day, counted).words}`}
      </span>
    </CellTips>
  );
}

const Head = memo(function Head({ dates, weeks }: { dates: readonly string[]; weeks: readonly number[] }) {
  return (
    <div className="hr hh" aria-hidden="true">
      <span />
      <div className="ws">
        {weeks.map((first) => (
          <span key={first}>
            <b>
              {first === dates.length - WEEK ? (
                <>
                  <s>Last </s>7 days
                </>
              ) : (
                <>
                  <s>Week of </s>
                  {dayName(dates[first]!)}
                </>
              )}
            </b>
            <span className="ds">
              {dates.slice(first, first + WEEK).map((date) => (
                <i key={date} className={/^S/.test(weekday(date)) ? 'we' : undefined}>
                  {Number(date.slice(8))}
                </i>
              ))}
            </span>
          </span>
        ))}
      </div>
      <span className="num">Flakes</span>
    </div>
  );
});

const Row = memo(function Row({
  s,
  dates,
  weeks,
  counted,
  open,
  at,
  label,
}: Pick<StepsProps, 'dates' | 'counted'> & {
  s: Step;
  weeks: readonly number[];
  open: boolean;
  /** the day the keys are on */
  at?: number;
  label: string;
}) {
  return (
    <button
      type="button"
      className={'hr' + (open ? ' on' : '')}
      aria-expanded={open}
      aria-label={label}
      data-row={s.id}
    >
      <StepName s={s} />
      <span className="ws" aria-hidden="true">
        {weeks.map((first) => (
          <Days
            key={first}
            s={s}
            dates={dates}
            first={first}
            counted={counted}
            at={at !== undefined && at >= first && at < first + WEEK ? at : undefined}
          />
        ))}
      </span>
      <span className="tot">
        <b>{s.flakes}</b>
        <small>{percent(s.flakes, s.runs)}</small>
      </span>
    </button>
  );
});

/** A week of a step by itself: a key goes on by a day, not over all of them. */
const Days = memo(function Days({
  s,
  dates,
  first,
  counted,
  at,
}: Pick<StepsProps, 'dates' | 'counted'> & { s: Step; first: number; at?: number }) {
  return (
    <span className="wc">
      {dates.slice(first, first + WEEK).map((date, i) => {
        const d = first + i;
        const cell = cellOf(s, d, counted);
        return (
          <i key={date} className={'c-' + cell.look + (d === at ? ' at' : '')} data-cell={`${s.id}.${d}`}>
            {cell.flakes > 0 && <b>{cell.flakes}</b>}
            {cell.real > 0 && <Glyph kind="fail" size={8} />}
          </i>
        );
      })}
    </span>
  );
});

const LOOKS: [Cell['look'], string][] = [
  ['ran', 'ran, no flakes'],
  ['f1', '1'],
  ['f2', '2'],
  ['f3', '3 and more flakes'],
  ['none', 'did not run'],
  ['unknown', 'ran, code not known'],
  ['open', 'not counted in full'],
];
/** Told only when the map has some. */
const RARE = new Set<Cell['look']>(['unknown', 'open']);

const Legend = memo(function Legend({ looks }: { looks: ReadonlySet<Cell['look']> }) {
  return (
    <div className="lgd">
      {LOOKS.filter(([look]) => !RARE.has(look) || looks.has(look)).map(([look, words]) => (
        <span key={look}>
          <i className={'c-' + look} />
          {words}
        </span>
      ))}
      <span>
        <Glyph kind="fail" size={8} />
        failed for real
      </span>
      <em>Click a day for its failures, a step for its panel</em>
    </div>
  );
});
