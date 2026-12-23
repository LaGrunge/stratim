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

// Who waits for whom: a thread from each person who waits to each who can move
// it. In a narrow window, where no thread would have a place, the same as a
// list: each who can move something, and under them those who wait for it.
import { useMemo, useRef, useState, useSyncExternalStore, type CSSProperties, type FocusEvent } from 'react';
import { count } from '../../lib/format';
import { oldest, type Person } from '../../lib/model/team';
import { ADMIN, rowsOf, threadsOf, waiting, type Thread } from '../../lib/model/waits';
import {
  Age,
  BOTS,
  Face,
  Hole,
  Moves,
  Name,
  NOBODY,
  useKept,
  useLate,
  useName,
  useTold,
  whatOf,
  type ViewProps,
} from './parts';

/** A card of the map, with the space to the next. */
const CARD = 44;
const STEP = 50;

// the map needs its three columns (TeamPhone.css has the same width)
const map = globalThis.matchMedia?.('(width >= 1000px)');
const onMap = (fn: () => void) => {
  map?.addEventListener('change', fn);
  return () => map?.removeEventListener('change', fn);
};
const useMap = () => useSyncExternalStore(onMap, () => map?.matches ?? true);

/** A long time in words, for a screen reader. */
function told(since: string | undefined, now: number): string {
  const m = Math.max(1, Math.round((now - Date.parse(since ?? '')) / 60_000)) || 1;
  return m < 60
    ? count(m, 'minute')
    : m < 1440
      ? count(Math.floor(m / 60), 'hour')
      : count(Math.floor(m / 1440), 'day');
}

export function Waits(v: ViewProps) {
  const { now, after } = useTold();
  const { people, found } = v;
  const all = useMemo(() => threadsOf(people, now, after), [people, now, after]);
  // of who is searched for, both whom they wait for and who waits for them
  const threads = useMemo(() => all.filter((t) => found(t.from.key) || found(t.to)), [all, found]);
  const lost = people.filter((p) => found(p.key) && p.waits.some((w) => w.kind === 'unread')).map((p) => p.key);
  const Threads = useMap() ? ThreadMap : List;
  return (
    <>
      {threads.length || lost.length ? (
        <Threads {...v} threads={threads} />
      ) : (
        people.some((p) => found(p.key)) && (
          <p className="empty">
            {all.length ? 'They wait for nobody, and nobody for them.' : 'Nobody waits for anybody.'}
          </p>
        )
      )}
      <Own {...v} threads={threads} />
    </>
  );
}

const useCard = ({ open, sel, onOpen }: ViewProps) => {
  const chosen = sel?.split('/')[0];
  return (key: string, cls = '') => ({
    type: 'button' as const,
    'data-person': key,
    className: 'nd' + cls + (chosen === key ? ' sel' : ''),
    'aria-expanded': open === key,
    onClick: () => onOpen(key),
  });
};

/** A thread in words: dagny waits for oskar: review #5102, 6 days */
function useWords() {
  const { now } = useTold();
  const name = useName();
  return (t: Thread, to: string) => {
    const from = name(t.from.login);
    const on = t.waits.map((w) => '#' + w.p.number).join(', ');
    return `${from} ${from === 'you' ? 'wait' : 'waits'} for ${to}: ${whatOf(t.waits)} ${on}, ${told(t.since, now)}.`;
  };
}

type WithThreads = ViewProps & { threads: Thread[] };

function ThreadMap(v: WithThreads) {
  const { people, found, threads, sel, held } = v;
  const [over, setOver] = useState<string>();
  const card = useCard(v);
  const words = useWords();
  const name = useName();
  const by = new Map(people.map((p) => [p.key, p]));
  const from = new Set(threads.map((t) => t.from.key));
  const ideal = waiting(people, threads).filter((k) => from.has(k) || found(k));
  const left = useKept(ideal, held, found);
  const ends = threads.map((t) => ({ from: ideal.indexOf(t.from.key), to: t.to }));
  const key = JSON.stringify(ends);
  // the ends, by what they are: a list read again seldom has others
  const rows = useKeptRows(
    useMemo(() => rowsOf(ends, ideal.length), [key]),
    held,
    found,
  );
  const hot = over ?? sel?.split('/')[0];
  const touch = (t: Thread) => t.from.key === hot || t.to === hot;
  const near = new Set(threads.filter(touch).flatMap((t) => [t.from.key, t.to]));
  const cls = (k: string) => (hot !== k && near.has(k) ? ' near' : '');
  const on = (k: string) => ({
    onPointerEnter: () => setOver(k),
    onPointerLeave: () => setOver(undefined),
    onFocus: (e: FocusEvent) => e.target.matches(':focus-visible') && setOver(k),
    onBlur: () => setOver(undefined),
  });
  const y = (row: number) => row * STEP + CARD / 2;
  const height = Math.max(left.length, ...[...rows.values()].map((r) => r + 1)) * STEP;
  return (
    <>
      <div className="mh">
        <h2>
          Waiting <span>A to Z</span>
        </h2>
        <h2>
          Can move it <span>next to who waits</span>
        </h2>
      </div>
      <div className={'map' + (hot && near.size ? ' hot' : '')} style={{ height }}>
        <div className="c">
          {left.map((k) => {
            const p = by.get(k);
            const mine = threads.filter((t) => t.from.key === k);
            const unread = p?.waits.filter((w) => w.kind === 'unread').length ?? 0;
            const o = mine.length ? oldest(mine, (t) => t.long) : undefined;
            const pulls = new Set(mine.flatMap((t) => t.waits.map((w) => w.p))).size;
            return (
              <button key={k} {...card(k, ' l' + cls(k))} {...on(k)}>
                {o && <Age since={o.since} long={o.long} />}
                <span className="w">
                  {o
                    ? count(pulls, 'PR') + (unread ? `, ${unread} not read` : '')
                    : unread
                      ? `${unread} not read yet`
                      : 'waits no more'}
                </span>
                <span className="who">
                  <Name login={p?.login ?? k} />
                </span>
                <Face login={p?.login ?? k} size={28} />
                <span className="vh">{mine.map((t) => words(t, nameOf(t.to, by, name))).join(' ')}</span>
              </button>
            );
          })}
        </div>
        <div className="th">
          <svg viewBox={`0 0 100 ${height}`} preserveAspectRatio="none" aria-hidden="true">
            {threads.map((t) => {
              const [a, b] = [y(left.indexOf(t.from.key)), y(rows.get(t.to) ?? 0)];
              return (
                <path
                  key={t.from.key + '>' + t.to}
                  d={`M0 ${a}H4C54 ${a} 46 ${b} 96 ${b}H100`}
                  className={(t.long ? 'long' : '') + (touch(t) ? ' mine' : '')}
                />
              );
            })}
          </svg>
          {threads.filter(touch).map((t) => {
            const out = t.from.key === hot;
            return (
              <span
                key={t.from.key + '>' + t.to}
                className={'lb' + (out ? ' e' : '')}
                aria-hidden="true"
                style={{ top: y(out ? (rows.get(t.to) ?? 0) : left.indexOf(t.from.key)) - 11 }}
              >
                {whatOf(t.waits)}
                <Age since={t.since} long={t.long} />
              </span>
            );
          })}
        </div>
        <div className="c r">
          {[...rows].map(([k, row]) => {
            const style: CSSProperties = { top: row * STEP };
            const mine = threads.filter((t) => t.to === k);
            const say = <span className="vh">{mine.map((t) => words(t, nameOf(k, by, name))).join(' ')}</span>;
            if (k === ADMIN)
              return (
                <div key={k} className={'nd' + cls(k)} style={style} {...on(k)}>
                  <Admin of={mine} />
                  {say}
                </div>
              );
            const p = by.get(k);
            return (
              <button key={k} {...card(k, cls(k))} style={style} {...on(k)}>
                <Face login={p?.login ?? k} size={28} />
                <span className="who">
                  <Name login={p?.login ?? k} />
                </span>
                {p && <Moves p={p} />}
                {say}
              </button>
            );
          })}
        </div>
      </div>
    </>
  );
}

const nameOf = (key: string, by: ReadonlyMap<string, Person>, name: (login: string) => string) =>
  key === ADMIN ? 'an admin' : name(by.get(key)?.login ?? key);

function Admin({ of }: { of: readonly Thread[] }) {
  const n = new Set(of.flatMap((t) => t.waits.map((w) => w.p))).size;
  return (
    <>
      <Hole icon="check" />
      <span className="who">
        <span className="nm">an admin</span>
      </span>
      <span className="mvs">
        <span className={'mv ' + (n ? 'tn-warn' : 'i3')}>
          {n > 0 && <i className="sq" />}
          {n ? `${n} to approve` : 'nothing to do'}
        </span>
      </span>
    </>
  );
}

/** The rows of the right side, kept as the places of the left one are (useKept). */
function useKeptRows(ideal: ReadonlyMap<string, number>, held: boolean, of: unknown): ReadonlyMap<string, number> {
  const kept = useRef(ideal);
  const asked = useRef(of);
  if (!held || asked.current !== of) kept.current = ideal;
  else
    for (const k of ideal.keys())
      if (!kept.current.has(k)) kept.current = new Map(kept.current).set(k, Math.max(-1, ...kept.current.values()) + 1);
  asked.current = of;
  return kept.current;
}

/** The threads as a list. */
function List(v: WithThreads) {
  const { people, found, threads, held } = v;
  const card = useCard(v);
  const words = useWords();
  const name = useName();
  const by = new Map(people.map((p) => [p.key, p]));
  const to = new Set(threads.map((t) => t.to));
  const keys = useKept(
    [...people.map((p) => p.key).filter((k) => to.has(k)), ...(to.has(ADMIN) ? [ADMIN] : [])],
    held,
    found,
  );
  const unread = people.filter((p) => found(p.key) && p.waits.some((w) => w.kind === 'unread'));
  return (
    <section className="wl" aria-label="Who waits for whom">
      {keys.length > 0 && (
        <h2>
          Can move it <span>and who waits for them</span>
        </h2>
      )}
      <ul className="gr">
        {keys.map((k) => {
          const p = by.get(k);
          const mine = threads.filter((t) => t.to === k);
          return (
            <li key={k} className="wc">
              {k === ADMIN ? (
                <div className="nd">
                  <Admin of={mine} />
                </div>
              ) : (
                <button {...card(k)}>
                  <Face login={p?.login ?? k} size={28} />
                  <span className="who">
                    <Name login={p?.login ?? k} />
                  </span>
                  {p && <Moves p={p} />}
                </button>
              )}
              <ul>
                {mine.map((t) => (
                  <li key={t.from.key} className={t.long ? 'long' : undefined}>
                    <button {...card(t.from.key, ' f')}>
                      <Face login={t.from.login} size={22} />
                      <span className="who">
                        <span className="nm">{name(t.from.login)}</span>
                      </span>
                      <span className="w">{whatOf(t.waits)}</span>
                      <Age since={t.since} long={t.long} />
                      <span className="vh">{words(t, nameOf(k, by, name))}</span>
                    </button>
                  </li>
                ))}
                {!mine.length && <li className="q">nobody waits any more</li>}
              </ul>
            </li>
          );
        })}
      </ul>
      {unread.length > 0 && (
        <>
          <h2>
            Not known yet <span>whom they wait for</span>
          </h2>
          <div className="gr">
            {unread.map((p) => (
              <button key={p.key} {...card(p.key)}>
                <Face login={p.login} size={28} />
                <span className="who">
                  <Name login={p.login} />
                </span>
                <span className="w">{count(p.waits.filter((w) => w.kind === 'unread').length, 'PR')} not read yet</span>
              </button>
            ))}
          </div>
        </>
      )}
    </section>
  );
}

/** Under the threads: whose moves no person waits for, and the pull requests that are of nobody. */
function Own(v: WithThreads) {
  const { people, found, threads, bots, nobody, held } = v;
  const card = useCard(v);
  const late = useLate();
  const by = new Map(people.map((p) => [p.key, p]));
  const to = new Set(threads.map((t) => t.to));
  const waits = new Set(threads.map((t) => t.from.key));
  // a reminder says what a thread does
  const own = (p: Person) =>
    p.moves.some((m) => m.p.group !== 'reviewers_silent') ||
    (!waits.has(p.key) && !p.waits.some((w) => w.kind === 'unread'));
  const ideal = people.filter((p) => found(p.key) && !to.has(p.key) && own(p)).map((p) => p.key);
  const keys = useKept(ideal, held, found);
  const shown = keys.flatMap((k) => by.get(k) ?? []);
  if (!shown.length && !bots.length && !nobody.length) return null;
  const pulls = (key: string, title: string, all: ViewProps['bots']) => {
    if (!all.length) return null;
    const o = oldest(
      all.map((p) => ({ p, since: p.waiting_since })),
      (x) => late.pull(x.p),
    );
    return (
      <button {...card(key)}>
        <Hole />
        <span className="who i2">
          <span className="nm">{title}</span>
        </span>
        <span className="mvs">
          <span className="mv i2">
            {count(all.length, 'PR')} <Age since={o.since} long={late.pull(o.p)} />
          </span>
        </span>
      </button>
    );
  };
  return (
    <section className="own" aria-label="No person waits for these">
      <h2>
        Their own move <span>no other person waits for it</span>
      </h2>
      <div className="gr">
        {shown.map((p) => (
          <button key={p.key} {...card(p.key)}>
            <Face login={p.login} size={28} />
            <span className="who">
              <Name login={p.login} />
            </span>
            <Moves p={p} />
          </button>
        ))}
        {pulls(BOTS, 'Opened by bots', bots)}
        {pulls(NOBODY, 'Nobody’s move', nobody)}
      </div>
    </section>
  );
}
