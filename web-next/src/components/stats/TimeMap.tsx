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

// Where the time goes as a map: the area of a cell is its time, filled is
// what grew since the week before, hatched its superseded part. A workflow
// opens its steps in the same place, and those too small for a cell of their
// own are one cell, which opens too. Each is a step of the history, so Back
// leads out again. Loaded when it is first asked for (Where.tsx).
import {
  Fragment,
  memo,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type KeyboardEvent,
  type ReactNode,
  type RefObject,
} from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { getRouteApi, useLocation, useRouter } from '@tanstack/react-router';
import { reportsQ } from '../../lib/api/reports';
import { withModifier } from '../../lib/focus';
import { count, hours, long } from '../../lib/format';
import { useShortcuts } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { more, readSteps, SAME, slower, type Row, type Said, type Stats } from '../../lib/model/stats';
import type { Cut, StatsSearch } from '../../lib/model/statsQuery';
import { beside, grew, layOut, placed, type Box, type Places } from '../../lib/model/treemap';
import { daysSaid, lastWeeks, sum } from '../../lib/model/weeks';
import { reasonOf } from '../../lib/reason';
import { BottomTip } from '../BottomTip';
import { Tip } from '../charts/Tip';
import { Icon } from '../glyphs';
import { RepoTag } from '../RepoTag';
import { Stale } from '../Report';
import { Close } from '../Sheet';
import { EVENT_ICON } from './parts';
import './TimeMap.css';

/** How long a cell glides, as in TimeMap.css. */
const GLIDE_MS = 560;
const GAP = 3;
/** The pointer rests on a workflow this long before its steps are read ahead. */
const REST_MS = 100;
/** The key of the cell of the smaller ones. */
const SMALLER = '\nsmaller';
const NOUN: Record<Cut, string> = { workflow: 'workflow', event: 'event', arch: 'architecture' };

const route = getRouteApi('/stats');

/** Where in the map one is, besides the workflow opened: kept with the entry of the history. */
interface Way {
  /** how many times the smaller workflows were opened, and then the smaller steps */
  small: [number, number];
  /** the entries before this one that lead here from further up, one level each */
  ups: number;
}

interface Item {
  key: string;
  row: Row;
  /** how many smaller ones it stands for */
  of?: number;
}

/** What the words of every cell of a level depend on. */
interface Told {
  superseded: boolean;
  /** the index of the first day counted in full */
  counted: number;
  /** the time of all its rows, and of the last week */
  whole: number;
  week: number;
  noun: string;
  /** what pressing one does, for who cannot see it */
  opens: string;
}

const timeOf = (r: Row, superseded: boolean) => (superseded ? r.supersededTotal : r.total);
const daysOf = (r: Row, superseded: boolean) => (superseded ? r.superseded : r.agent);

/** 33%, 0.4%, <0.1% */
const share = (a: number, b: number) => {
  const p = b ? (a / b) * 100 : 0;
  return (p >= 1 || !p ? Math.round(p) : p < 0.1 ? '<0.1' : p.toFixed(1)) + '%';
};

/** Several rows as one. */
function added(rows: readonly Row[]): Row {
  const days = (of: (r: Row) => number[]) => of(rows[0]!).map((_, d) => sum(rows.map((r) => of(r)[d] ?? 0)));
  const all = (of: (r: Row) => number) => sum(rows.map(of));
  return {
    key: SMALLER,
    name: '',
    agent: days((r) => r.agent),
    superseded: days((r) => r.superseded),
    total: all((r) => r.total),
    supersededTotal: all((r) => r.supersededTotal),
    runs: all((r) => r.runs),
    supersededRuns: all((r) => r.supersededRuns),
  };
}

/** All that is known of a cell, in words. */
function tell({ row: r, of }: Item, { superseded, counted, whole, week, noun }: Told) {
  const [now, before] = lastWeeks(daysOf(r, superseded), counted);
  const said = more(now, before);
  const time = timeOf(r, superseded);
  const ofIts = share(r.supersededTotal, r.total);
  const lines: [string, string][] = superseded
    ? [
        ['Superseded', `${hours(time)} · ${share(time, whole)}`],
        ['Of its agent time', ofIts],
        ['Superseded runs', String(r.supersededRuns)],
      ]
    : [
        ['Agent time', `${hours(time)} · ${share(time, whole)}`],
        ['Superseded', r.supersededTotal ? `${hours(r.supersededTotal)} · ${ofIts}` : 'none'],
        ['Runs', String(r.runs)],
      ];
  if (said) lines.push(['Last 7 days', `${hours(now!)}, ${said === SAME ? said.text : 'was ' + hours(before!)}`]);
  const m = !superseded && r.medians;
  if (m && m.now !== null) {
    const than = slower(m.now, m.before);
    lines.push(['Median run', long(m.now) + (than ? `, ${than.text}` : '')]);
  }
  return {
    title: of ? count(of, 'smaller ' + noun) : r.name,
    said: said === SAME ? undefined : said,
    grown: grew(now, before, week),
    lines,
  };
}

interface Drawn {
  id: number;
  item: Item;
  box: Box;
}

export interface TimeMapProps {
  s: Stats;
  /** the rows of the cut */
  rows: Row[];
  by: Cut;
  superseded: boolean;
  /** the key of the row that is open */
  open?: string;
  /** it was switched to by hand: its cells grow in */
  switched: boolean;
  /** the row that had the focus in the list */
  focused?: string;
  onOpen: (key: string | undefined) => void;
}

export default function TimeMap({ s, rows, by, superseded, open, switched, focused, onOpen }: TimeMapProps) {
  const qc = useQueryClient();
  const phone = useLayout() === 'phone';
  const workflows = by === 'workflow';
  const way = useLocation({ select: (l) => (l.state as { map?: Way }).map });
  const [under, low] = way?.small ?? [0, 0];

  const opened = workflows ? rows.find((r) => r.key === open) : undefined;
  const stepsOf = (r: Row | undefined) => reportsQ.statsSteps(r?.repoId ?? 0, r?.name ?? '', s.dates.length);
  const steps = useQuery({
    ...stepsOf(opened),
    enabled: !!opened,
    select: readSteps,
    // of another period, not of another workflow
    placeholderData: (was, of) =>
      of?.queryKey[1] === opened?.repoId && of?.queryKey[2] === opened?.name ? was : undefined,
  });
  // until they are read the level before stands
  const inside = opened && steps.data;

  // ---- the cells
  const box = useRef<HTMLDivElement>(null);
  const [size, settled] = useSize(box, switched);
  const from = inside ? inside.rows : rows;
  const ranked = useMemo(
    () => from.filter((r) => timeOf(r, superseded) > 0).sort((a, b) => timeOf(b, superseded) - timeOf(a, superseded)),
    [from, superseded],
  );
  const deepest = inside ? low : under;
  const level = useMemo(() => {
    const room = {
      width: size.width,
      height: ranked.length < 2 ? 132 : size.flat ? 300 : phone ? (workflows ? 560 : 480) : workflows ? 440 : 300,
      // of an event or an architecture there are few: each has its own
      words: !workflows ? 0 : phone ? 5200 : 4800,
      press: phone ? 3100 : 1300,
    };
    if (!room.width) return { rows: ranked, items: [], boxes: [], height: room.height, deep: 0 };
    for (let [left, deep] = [ranked, 0]; ; deep++) {
      const { own, boxes, height } = layOut(
        left.map((r) => timeOf(r, superseded)),
        room,
      );
      const smaller = left.slice(own);
      if (deep < deepest && smaller.length) {
        left = smaller;
        continue;
      }
      const items: Item[] = left.slice(0, own).map((row) => ({ key: row.key, row }));
      if (smaller.length) items.push({ key: SMALLER, of: smaller.length, row: added(smaller) });
      return {
        rows: left,
        items,
        boxes: boxes.map((b) => ({ x: b.x + GAP / 2, y: b.y + GAP / 2, w: b.w - GAP, h: b.h - GAP })),
        height,
        deep,
      };
    }
  }, [ranked, superseded, deepest, size, phone, workflows]);
  const { items, boxes, deep } = level;
  const name = inside ? `steps ${deep} ${opened.key}` : `${by} ${deep}`;
  const { cells, gone } = useCells(name, items, boxes);

  const told = useMemo((): Told => {
    const counted = inside ? inside.counted : s.counted;
    return {
      superseded,
      counted,
      whole: sum(from.map((r) => timeOf(r, superseded))),
      week: sum(from.map((r) => lastWeeks(daysOf(r, superseded), counted)[0] ?? 0)),
      noun: inside ? 'step' : NOUN[by],
      opens: workflows && !inside ? 'Opens its steps' : '',
    };
  }, [inside, from, superseded, s, by, workflows]);
  // in a narrow cell without what several steps begin with: they differ in the rest
  const heads = useMemo(() => {
    const all = inside ? level.rows.map((r) => headOf(r.name)) : [];
    return new Set(all.filter((h, i) => h && all.indexOf(h) !== i));
  }, [inside, level]);

  // ---- the ways in and out
  /** Gone on from here, and what had the focus then: it may be gone once the cells are there. */
  const moved = useRef<{ from: Element | null } | undefined>(focused === undefined ? undefined : { from: null });
  const router = useRouter();
  const navigate = route.useNavigate();
  // as deep as is drawn: of fewer rows than there were, none may be too small
  const above = opened ? under : Math.min(under, deep);
  const lower = inside ? Math.min(low, deep) : low;
  const depth = above + (opened ? 1 : 0) + lower;
  const go = (to: string | undefined, small: Way['small'], ups: number, replace: boolean) =>
    void navigate({ search: (was) => ({ ...was, open: to }), state: { map: { small, ups } } as object, replace });
  // while the steps are read another workflow may be pressed: that one instead
  const into = (to: string | undefined, small: Way['small']) => {
    const instead = !!opened && !inside;
    moved.current = { from: document.activeElement };
    go(to, small, (way?.ups ?? 0) + (instead ? 0 : 1), instead);
  };
  const out = (levels: number, to: string | undefined, small: Way['small']) => {
    moved.current = { from: document.activeElement };
    if ((way?.ups ?? 0) < levels) return go(to, small, 0, true);
    // the entry is of when one went in: the period or the mode chosen since then stay
    const search = { ...(router.latestLocation.search as StatsSearch), open: to };
    const heard = router.history.subscribe(({ location, action }) => {
      heard();
      if (action.type === 'PUSH' || action.type === 'REPLACE') return;
      const ups = (location.state as { map?: Way }).map?.ups ?? 0;
      void navigate({ search, state: { map: { small, ups } } as object, replace: true });
    });
    router.history.go(-levels);
  };
  const up = () => {
    if (lower) out(1, open, [under, lower - 1]);
    else if (opened) out(1, undefined, [under, 0]);
    else out(1, undefined, [above - 1, 0]);
  };

  // ---- the focus: one stop of Tab, the arrows go to the cell beside
  const [at, setAt] = useState<string>();
  const here = Math.max(
    0,
    cells.findIndex((c) => c.item.key === at),
  );
  const focus = (i: number) => {
    const c = cells[i];
    if (!c) return;
    setAt(c.item.key);
    box.current?.querySelector<HTMLElement>(`[data-id="${c.id}"]`)?.focus();
  };
  // from the list by the key: on to the same row
  const last = useRef({ name: '', depth: Infinity, key: focused });
  useLayoutEffect(() => {
    if (!cells.length) return;
    const was = last.current;
    last.current = { name, depth, key: lower || (!opened && deep) ? SMALLER : (opened?.key ?? '') };
    if (was.name === name) return;
    setTip(undefined);
    setCard(undefined);
    const now = document.activeElement;
    const gone = moved.current && (now === moved.current.from || !now || now === document.body);
    moved.current = undefined;
    // the steps may come late: not from where one has gone meanwhile
    if (!gone && !box.current?.contains(now)) return;
    // out again: to the cell that led in
    focus(
      depth < was.depth
        ? Math.max(
            0,
            items.findIndex((i) => i.key === was.key),
          )
        : 0,
    );
  });
  const chosen = !workflows && open !== undefined;
  useShortcuts({ Escape: () => (chosen ? onOpen(undefined) : up()) }, chosen || depth > 0);
  const key = (e: KeyboardEvent) => {
    if (withModifier(e) || !cells.length) return;
    const end = cells.length - 1;
    const to = { j: Math.min(end, here + 1), k: Math.max(0, here - 1), Home: 0, End: end }[e.key];
    if (to === undefined && !e.key.startsWith('Arrow')) return;
    e.preventDefault();
    focus(to ?? beside(boxes, here, e.key));
  };

  // ---- what a cell tells: beside the pointer or the focus, to a finger at the bottom
  const [tip, setTip] = useState<{ key: string; x: number; y: number }>();
  const [card, setCard] = useState<string>();
  const find = (k: string | undefined) => (k === undefined ? undefined : cells.find((c) => c.item.key === k));
  const cellAt = (e: { target: EventTarget }) =>
    find((e.target as Element).closest<HTMLElement>('.tm-c:not(.gone)')?.dataset.key);
  const ahead = useRef<{ key?: string; timer?: ReturnType<typeof setTimeout> }>({});
  useEffect(() => () => clearTimeout(ahead.current.timer), []);
  const pointAt = (c: Drawn | undefined) => {
    if (ahead.current.key === c?.item.key) return;
    clearTimeout(ahead.current.timer);
    ahead.current = { key: c?.item.key };
    if (c && !c.item.of && told.opens)
      ahead.current.timer = setTimeout(() => void qc.prefetchQuery(stepsOf(c.item.row)), REST_MS);
  };
  /** Asked of the press: in Safari the click after a finger says it is a mouse's. */
  const pressed = useRef<{ finger: boolean; card?: string }>({ finger: false });
  const press = ({ item }: Drawn, finger: boolean) => {
    if (item.of) return inside ? into(open, [under, deep + 1]) : into(undefined, [deep + 1, 0]);
    const off = item.key === open;
    if (finger) setCard((workflows ? pressed.current.card === item.key : off) ? undefined : item.key);
    if (!workflows) onOpen(off ? undefined : item.key);
    else if (!finger && !inside) into(item.key, [deep, 0]);
  };
  useEffect(() => {
    // what tells of a cell must not lie on it; its first line stays in view
    const page = box.current?.closest('.rp-body');
    const cell = box.current?.querySelector('.tm-c.told')?.getBoundingClientRect();
    const over = document.querySelector('.btm-tip')?.getBoundingClientRect();
    if (page && cell && over && cell.bottom > over.top && cell.right > over.left)
      page.scrollTop += Math.min(cell.bottom - over.top + 8, cell.top - page.getBoundingClientRect().top - 8);
  }, [card]);

  const pointed = find(tip?.key);
  const picked = find(card);
  const sumOf = hours(sum(level.rows.map((r) => timeOf(r, superseded))));
  const days = level.rows[0]?.agent.length ?? s.dates.length;
  const plural = NOUN[by] + 's';
  const title = inside
    ? count(level.rows.length, deep ? 'smaller step' : 'step')
    : count(level.rows.length, (deep ? 'smaller ' : '') + NOUN[by]);
  const reading = !!opened && !inside;
  return (
    <div className="card tm" data-testid="map">
      {inside && steps.error && (
        <Stale
          at={steps.dataUpdatedAt}
          error={steps.error}
          busy={steps.isFetching}
          onRetry={() => void steps.refetch()}
        />
      )}
      <div className={depth ? 'tm-h in' : 'tm-h'}>
        {depth > 0 && (
          <nav aria-label="Out of the map">
            <Crumb back onClick={() => out(depth, undefined, [0, 0])}>
              All {plural}
            </Crumb>
            {opened && under > 0 && <Crumb onClick={() => out(1 + lower, undefined, [under, 0])}>Smaller ones</Crumb>}
          </nav>
        )}
        {opened && (
          <span className="tm-w">
            <RepoTag repo={opened.repo!} />
            {inside && deep ? (
              <Crumb onClick={() => out(lower, open, [under, 0])}>{opened.name}</Crumb>
            ) : (
              <b title={opened.name}>{broken(opened.name)}</b>
            )}
          </span>
        )}
        {(!opened || (inside && deep > 0)) && <b>{title}</b>}
        {reading && steps.error ? (
          <span className="end" role="alert">
            The steps could not be read: {reasonOf(steps.error)}{' '}
            <button type="button" className="lnk" onClick={() => void steps.refetch()}>
              Try again
            </button>
          </span>
        ) : reading ? (
          <span className="end late">Reading the steps…</span>
        ) : (
          <span className="end">
            {inside && !deep && <span className="tm-of">{title} · </span>}
            <b>{sumOf}</b> {superseded && 'superseded '}in {days} days
          </span>
        )}
      </div>
      <div
        className={'tm-m' + (settled ? '' : ' still') + (switched ? ' in' : '') + (superseded ? ' sup' : '')}
        ref={box}
        style={{ height: level.height }}
        role="group"
        aria-label={
          `${superseded ? 'Superseded time' : 'Agent time'} by ${inside ? `step of ${opened.name}` : NOUN[by]}, a map: ` +
          'the arrow keys go over its cells. The list has the same numbers.'
        }
        onKeyDown={key}
        onPointerDown={(e) => {
          pressed.current = { finger: e.pointerType !== 'mouse', card };
        }}
        onClick={(e) => {
          const c = cellAt(e);
          // the keyboard has no detail
          if (c) press(c, e.detail > 0 && pressed.current.finger);
        }}
        onPointerLeave={() => {
          setTip(undefined);
          pointAt(undefined);
        }}
        onPointerMove={(e) => {
          if (e.pointerType !== 'mouse') return;
          const c = cellAt(e);
          setTip(c && { key: c.item.key, x: e.clientX, y: e.clientY });
          pointAt(c);
        }}
        onFocus={(e) => {
          const c = cellAt(e);
          if (!c) return;
          setAt(c.item.key);
          if (!e.target.matches(':focus-visible')) return;
          const { left, top } = e.currentTarget.getBoundingClientRect();
          const { x, y, w, h } = c.box;
          setTip({ key: c.item.key, x: left + x + Math.min(w - 14, 180), y: top + y + Math.min(h - 22, 70) });
        }}
        onBlur={() => setTip(undefined)}
      >
        {[...cells, ...gone]
          // an element that changes its place among the others does not glide
          .sort((a, b) => a.id - b.id)
          .map((c) => (
            <Cell
              key={c.id}
              {...c}
              level={name}
              told={told}
              heads={heads}
              gone={gone.includes(c)}
              stop={c === cells[here]}
              pressed={workflows ? undefined : c.item.key === open}
              on={c.item.key === open && !inside}
              tells={c.item.key === card}
              icon={by === 'event'}
            />
          ))}
        {!ranked.length && size.width > 0 && (
          <p className="tb-e">
            {superseded
              ? `Nothing was superseded in ${daysSaid(s)}.`
              : `No agent time in ${daysSaid(s)}: nothing to draw.`}
          </p>
        )}
      </div>
      <span className="vh" role="status">
        {inside ? `${opened.name}: ${title}` : reading && !steps.error ? 'Reading the steps' : title}
      </span>
      {ranked.length > 0 && <Legend told={told} days={days} keys={[!inside, depth > 0 || chosen]} />}
      {pointed && !picked && <CellTip c={pointed} told={told} x={tip!.x} y={tip!.y} />}
      {picked && (
        <BottomTip onClose={() => setCard(undefined)}>
          <CellCard
            c={picked}
            told={told}
            onClose={() => setCard(undefined)}
            onOpen={() => {
              // not left over the map while the steps are read
              setCard(undefined);
              into(picked.item.key, [deep, 0]);
            }}
          />
        </BottomTip>
      )}
    </div>
  );
}

/** mtr: columnstore/ of mtr: columnstore/basic; nothing of a name without one */
const headOf = (name: string) => /^(.*\/|[^:]+: )(?=.)/.exec(name)?.[0] ?? '';

/**
 * The width of the map, and whether its cells may glide: not when it is drawn
 * for the first time, nor when the window changes; switched to by hand it is
 * let grow in.
 */
function useSize(box: RefObject<HTMLElement | null>, switched: boolean) {
  const [size, setSize] = useState({ width: 0, flat: false });
  const [settled, setSettled] = useState(switched ? undefined : size);
  useLayoutEffect(() => {
    const read = () => {
      // a phone on its side: no higher than the window shows
      const now = { width: box.current!.clientWidth, flat: window.innerHeight < 500 };
      setSize((was) => (was.width === now.width && was.flat === now.flat ? was : now));
    };
    read();
    const seen = new ResizeObserver(read);
    seen.observe(box.current!);
    return () => seen.disconnect();
  }, [box]);
  useEffect(() => {
    if (!size.width) return;
    let f = requestAnimationFrame(() => (f = requestAnimationFrame(() => setSettled(size))));
    return () => cancelAnimationFrame(f);
  }, [size]);
  return [size, settled === undefined || settled === size] as const;
}

/** The elements that draw the cells (placed), and those on their way out. */
function useCells(level: string, items: readonly Item[], boxes: readonly Box[]) {
  const stamp = level + '\n' + items.map((i) => i.key).join('\n');
  const [shown, setShown] = useState<{ stamp?: string; places?: Places; gone: Drawn[] }>({ gone: [] });
  const drawn = useRef<Drawn[]>([]);
  if (items.length && shown.stamp !== stamp) {
    const places = placed(
      shown.places,
      level,
      items.map((i) => i.key),
    );
    const ids = new Set(places.cells.map((c) => c.id));
    setShown({ stamp, places, gone: [...shown.gone, ...drawn.current].filter((c) => !ids.has(c.id)) });
  }
  const { places, gone } = shown;
  const cells = useMemo(
    () =>
      shown.stamp === stamp ? items.map((item, i): Drawn => ({ id: places!.cells[i]!.id, item, box: boxes[i]! })) : [],
    [shown.stamp, stamp, places, items, boxes],
  );
  useLayoutEffect(() => {
    drawn.current = cells;
  }, [cells]);
  useEffect(() => {
    if (!gone.length) return;
    const t = setTimeout(() => setShown((was) => ({ ...was, gone: [] })), GLIDE_MS);
    return () => clearTimeout(t);
  }, [gone]);
  return { cells, gone };
}

function Crumb({ back, onClick, children }: { back?: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" className={back ? 'tm-b back' : 'tm-b'} onClick={onClick}>
      {back && <Icon name="chev-r" size={14} />}
      <span>{children}</span>
    </button>
  );
}

const Grew = () => <i className="tm-g" />;

interface CellProps extends Drawn {
  level: string;
  told: Told;
  heads: ReadonlySet<string>;
  gone: boolean;
  /** where Tab stops */
  stop: boolean;
  /** of an event or an architecture: whether the chart tells it apart */
  pressed?: boolean;
  /** its steps are being read, or it is chosen */
  on: boolean;
  /** the card at the bottom is of it */
  tells: boolean;
  /** an event has one */
  icon: boolean;
}

/** A name that may go on in the next line after a /, a : or a _ too, as after a hyphen; nowhere else. */
const broken = (name: string) =>
  name.split(/(?<=[/_:])/).map((part, i) => (
    <Fragment key={i}>
      {i > 0 && <wbr />}
      {part}
    </Fragment>
  ));

/** As many words as it has room for; the time goes last. */
const Cell = memo(function Cell({ id, item, box: b, level, told, heads, ...is }: CellProps) {
  const { row: r, of } = item;
  const { title, said, grown, lines } = tell(item, told);
  const big = b.w >= 210 && b.h >= 120;
  const words = b.w >= 54 && b.h >= 50;
  const change = said && b.w >= 104 && b.h >= (big ? 120 : 92) ? said : undefined;
  // the lines left for the name
  const name = Math.max(1, Math.min(3, Math.floor((b.h - (big ? 74 : 38) - (change ? 20 : 0)) / 19)));
  const part = told.superseded ? 1 : r.total ? r.supersededTotal / r.total : 0;
  const head = headOf(r.name);
  const short = b.w < 170 && heads.has(head) ? title.slice(head.length) : title;
  const time = hours(timeOf(r, told.superseded));
  const passive = !of && told.noun === 'step';
  const cls = { gone: is.gone, grew: grown, rest: !!of, flat: passive, big, on: is.on || is.tells, told: is.tells };
  return (
    <button
      type="button"
      className={['tm-c', ...Object.entries(cls).flatMap(([c, on]) => (on ? c : []))].join(' ')}
      style={
        { left: b.x, top: b.y, width: b.w, height: b.h, '--part': part * 100 + '%', '--lines': name } as CSSProperties
      }
      data-id={id}
      data-key={item.key}
      data-row={is.gone ? undefined : item.key}
      tabIndex={is.stop ? 0 : -1}
      inert={is.gone}
      aria-pressed={is.pressed}
      aria-label={
        `${r.repo ? r.repo + ' ' : ''}${title}: ${lines.map((l) => l.join(' ')).join(', ')}` +
        `${grown ? ', grew' : ''}. ${of ? 'Opens them' : told.opens}`.trimEnd()
      }
    >
      {part * b.h > 3 && !of && <i className="tm-x" />}
      {words ? (
        <span className="tm-l" key={level + item.key}>
          <span className={name > 1 ? 'tm-n' : 'tm-n one'}>
            {r.repo !== undefined && b.w >= (name > 1 ? 80 : 150) && <RepoTag repo={r.repo} />}{' '}
            {is.icon && !of && <Icon name={EVENT_ICON[item.key] ?? 'pipes'} />}
            <b className={passive ? 'mono' : undefined}>
              {of && b.w < 104 ? `${of} more` : name > 1 ? broken(short) : short}
            </b>
          </span>
          <span className="tm-v">
            <b>{time}</b>
            {b.w >= 92 && <span>{share(timeOf(r, told.superseded), told.whole)}</span>}
            {grown && !change && <Grew />}
          </span>
          {change && <Changed said={change} grown={grown} />}
        </span>
      ) : b.w >= 42 && b.h >= 20 ? (
        <span className="tm-l tiny" key={level + item.key}>
          {b.w >= 120 && <span>{short}</span>}
          {time}
          {grown && b.w >= 62 && <Grew />}
        </span>
      ) : (
        grown && (
          <span className="tm-l tiny" key={level + item.key}>
            <Grew />
          </span>
        )
      )}
    </button>
  );
});

const Changed = ({ said, grown }: { said: Said; grown: boolean }) => (
  <span className="tm-s">
    {grown && <Grew />}
    {said.text}
  </span>
);

function Legend({ told, days, keys: [opens, back] }: { told: Told; days: number; keys: [boolean, boolean] }) {
  return (
    <div className="dc-lg tm-k">
      <span>area: {told.superseded ? 'superseded time' : 'agent time'}</span>
      {told.counted <= days - 14 ? (
        <span>
          <i className="tm-kg">
            <Grew />
          </i>
          grew in the last 7 days
        </span>
      ) : (
        <span>no week before to compare with yet</span>
      )}
      {!told.superseded && (
        <span>
          <i className="h" />
          superseded
        </span>
      )}
      <span className="end keys" aria-hidden="true">
        {opens && (
          <>
            <kbd>↵</kbd> open
          </>
        )}{' '}
        {back && (
          <>
            <kbd>Esc</kbd> back
          </>
        )}
      </span>
    </div>
  );
}

function CellTip({ c, told, x, y }: { c: Drawn; told: Told; x: number; y: number }) {
  const { title, lines } = tell(c.item, told);
  const { repo } = c.item.row;
  return (
    <Tip
      x={Math.min(x, window.innerWidth - 352)}
      y={Math.min(y, window.innerHeight - 190)}
      head={(repo ? repo + ' · ' : '') + title}
      lines={lines}
    />
  );
}

/** The same to a finger, and the way in. */
function CellCard({ c, told, onClose, onOpen }: { c: Drawn; told: Told; onClose: () => void; onOpen: () => void }) {
  const { title, lines } = tell(c.item, told);
  const { repo } = c.item.row;
  return (
    // outside of the page: its own root, as the rules of a screen want one
    <section className="stats tm-card" aria-label={title}>
      <header>
        {repo && <RepoTag repo={repo} />}
        <b>{broken(title)}</b>
        <Close onClick={onClose} />
      </header>
      <dl role="status">
        {lines.map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
      {told.opens && (
        <button type="button" className="btn pri" onClick={onOpen}>
          Show its steps
        </button>
      )}
    </section>
  );
}
