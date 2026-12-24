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

// When a cron runs: in words or as an expression, each follows the other, and
// the zone whose clocks count.
import { useId, useState, type ReactNode } from 'react';
import type { CronProblem } from '../../lib/api/types';
import { sentence } from '../../lib/model/crons';
import { withSchedule, withWords, wordsFault, type CronForm } from '../../lib/model/cronForm';
import { EVERY, KINDS, mostNth, timeText, type Kind, type Words } from '../../lib/model/scheduleForm';
import { scheduleWords } from '../../lib/model/schedule';
import { Icon } from '../glyphs';
import { Segments } from '../Segments';

const PARTS = [
  ['minute', 'minute'],
  ['hour', 'hour'],
  ['day_of_month', 'day of month'],
  ['month', 'month'],
  ['day_of_week', 'day of week'],
] as const;
/** From Monday on, as a week is read here. */
const DAYS = [
  [1, 'Monday'],
  [2, 'Tuesday'],
  [3, 'Wednesday'],
  [4, 'Thursday'],
  [5, 'Friday'],
  [6, 'Saturday'],
  [0, 'Sunday'],
] as const;

function ordinal(n: number): string {
  const end = n % 100 > 10 && n % 100 < 14 ? 0 : n % 10;
  return n + (['th', 'st', 'nd', 'rd'][end] ?? 'th');
}

let zones: string[] | undefined;
const allZones = () => (zones ??= Intl.supportedValuesOf('timeZone').filter((z) => z !== 'UTC'));

export function When({
  form,
  zone,
  usual,
  own,
  problem,
  zoneProblem,
  onChange,
}: {
  form: CronForm;
  zone: string;
  /** what most crons of the repository have */
  usual: string | undefined;
  /** the reader's */
  own: string;
  problem: CronProblem | undefined;
  zoneProblem: CronProblem | undefined;
  onChange: (to: (f: CronForm) => CronForm, typed?: boolean) => void;
}) {
  const id = useId();
  const [touched, setTouched] = useState(false);
  const [typing, setTyping] = useState(false);
  const change = (to: (f: CronForm) => CronForm, typed?: boolean) => {
    setTouched(true);
    onChange(to, typed);
  };
  const { words, said, schedule } = form;
  const set = (to: Partial<Words>, typed?: boolean) => change((f) => withWords(f, to), typed);
  const fault = wordsFault(form);
  const near = [...new Set([zone, usual, own, 'UTC'])].filter((z) => z !== undefined);
  const five = !schedule.trim().startsWith('@') && (typing || !!problem?.part);
  return (
    <section className="f o2">
      <h2>When</h2>
      <Segments<Kind | ''>
        label="How often"
        value={said ? words.kind : ''}
        options={KINDS}
        onChange={(kind) => kind && set({ kind })}
      />
      <div className="say" data-testid="cron-words">
        {said ? (
          <InWords words={words} fault={fault} describedBy={id + 'w'} onSet={set} />
        ) : (
          <span className="q">
            {problem ? 'The expression has a mistake.' : sayOf(schedule)} Choose one above to begin from words.
          </span>
        )}
      </div>
      {fault && (
        <p className="bad" id={id + 'w'}>
          {fault}
        </p>
      )}
      <div className="xz">
        <div>
          <label className="lb" htmlFor={id + 'x'}>
            Or as a cron expression
          </label>
          <input
            id={id + 'x'}
            className={'in' + (problem ? ' bad' : '')}
            value={schedule}
            autoCapitalize="off"
            autoComplete="off"
            spellCheck={false}
            aria-invalid={!!problem || undefined}
            aria-describedby={id + 'g'}
            data-fault={problem ? true : undefined}
            data-testid="cron-expression"
            onFocus={() => setTyping(true)}
            onBlur={() => setTyping(false)}
            onChange={(e) => change((f) => withSchedule(f, e.target.value), true)}
          />
          <div id={id + 'g'}>
            {five && (
              <p className="guide">
                {PARTS.map(([part, name]) => (
                  <span key={part} className={problem?.part === part ? 'w' : undefined}>
                    {name}
                  </span>
                ))}
              </p>
            )}
            {problem ? (
              <p className="bad" role="alert">
                {sentence(problem.message)}
              </p>
            ) : (
              !touched && !five && <p className="hp">Change either: the other follows.</p>
            )}
          </div>
        </div>
        <div>
          <label className="lb" htmlFor={id + 'z'}>
            Time zone
          </label>
          <Pick
            id={id + 'z'}
            value={zone}
            bad={!!zoneProblem}
            describedBy={id + 'zh'}
            onPick={(timezone) => onChange((f) => ({ ...f, timezone }))}
          >
            <optgroup label="Near at hand">
              {near.map((z) => (
                <option key={z}>{z}</option>
              ))}
            </optgroup>
            <optgroup label="All">
              {allZones()
                .filter((z) => !near.includes(z))
                .map((z) => (
                  <option key={z}>{z}</option>
                ))}
            </optgroup>
          </Pick>
          <p className={zoneProblem ? 'bad' : 'hp'} id={id + 'zh'}>
            {zoneProblem ? sentence(zoneProblem.message) : usual && usual !== zone && `Most crons here have ${usual}.`}
          </p>
        </div>
      </div>
    </section>
  );
}

/** What the list says of an expression, as the sentence of its row. */
const sayOf = (schedule: string) => {
  const words = scheduleWords(schedule);
  return words ? words + '.' : 'Only the expression can say this one.';
};

function InWords({
  words: w,
  fault,
  describedBy,
  onSet,
}: {
  words: Words;
  fault: string | undefined;
  describedBy: string;
  onSet: (to: Partial<Words>, typed?: boolean) => void;
}) {
  const noDay = w.kind === 'days' && !w.days.length;
  const time = (
    <input
      className={'in tm' + (fault && !noDay ? ' bad' : '')}
      value={w.time}
      inputMode="numeric"
      autoComplete="off"
      maxLength={5}
      aria-label={w.kind === 'hours' ? 'From' : 'At'}
      aria-invalid={(!!fault && !noDay) || undefined}
      aria-describedby={fault ? describedBy : undefined}
      data-fault={fault && !noDay ? true : undefined}
      data-testid="cron-time"
      onChange={(e) => onSet({ time: e.target.value }, true)}
      onBlur={() => w.time !== timeText(w.time) && onSet({ time: timeText(w.time) })}
    />
  );
  switch (w.kind) {
    case 'day':
      return <>At {time}</>;
    case 'days':
      return (
        <>
          <span className="days" role="group" aria-label="Days">
            {DAYS.map(([d, name], i) => (
              <button
                key={d}
                type="button"
                aria-label={name}
                aria-pressed={w.days.includes(d)}
                data-fault={noDay && i === 0 ? true : undefined}
                onClick={() => onSet({ days: w.days.includes(d) ? w.days.filter((x) => x !== d) : [...w.days, d] })}
              >
                {name.slice(0, 2)}
              </button>
            ))}
          </span>
          at {time}
        </>
      );
    case 'hours':
      return (
        <>
          Every
          <Pick label="Hours" value={String(w.every)} onPick={(n) => onSet({ every: Number(n) })}>
            {EVERY.map((n) => (
              <option key={n} value={n}>
                {n === 1 ? 'hour' : `${n} hours`}
              </option>
            ))}
          </Pick>
          from {time}
        </>
      );
    case 'month':
      return (
        <>
          On the
          <Pick label="Which" value={String(w.nth)} onPick={(n) => onSet({ nth: Number(n) })}>
            {Array.from({ length: mostNth(w) }, (_, i) => (
              <option key={i} value={i + 1}>
                {ordinal(i + 1)}
              </option>
            ))}
            <option value={0}>last</option>
          </Pick>
          <Pick
            label="Of what"
            value={String(w.weekday ?? '')}
            onPick={(d) => {
              const weekday = d === '' ? undefined : Number(d);
              onSet({ weekday, nth: Math.min(w.nth, mostNth({ ...w, weekday })) });
            }}
          >
            <option value="">day</option>
            {DAYS.map(([d, name]) => (
              <option key={d} value={d}>
                {name}
              </option>
            ))}
          </Pick>
          at {time}
        </>
      );
  }
}

/** A list of the browser in the frame of a field. */
export function Pick({
  id,
  label,
  value,
  bad,
  describedBy,
  onPick,
  children,
}: {
  id?: string;
  label?: string;
  value: string;
  bad?: boolean;
  describedBy?: string;
  onPick: (value: string) => void;
  children: ReactNode;
}) {
  return (
    <span className={'in' + (bad ? ' bad' : '')}>
      <select
        id={id}
        aria-label={label}
        value={value}
        aria-invalid={bad || undefined}
        aria-describedby={describedBy}
        data-fault={bad || undefined}
        onChange={(e) => onPick(e.target.value)}
      >
        {children}
      </select>
      <Icon name="chev-d" size={14} />
    </span>
  );
}
