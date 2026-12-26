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

// The log window. A log of millions of lines (the "300 MB" fixture has 4.2M)
// does not fit a scrolling element: browsers cap its height near 33M px, and
// 4.2M lines of 22 px are 92M. So the view keeps its own place in the log
// (lib/model/logScroll.ts) and draws only the rows on screen; the wheel, the
// keys, a finger and the minimap move it. With `wrap` the rows are as high as
// their text, measured as they are drawn. Lines come in pages of LOG_PAGE from
// the log window API, fetched as they come into view and cached by TanStack
// Query. A running step's view follows the tail while `follow` is on;
// scrolling up turns it off. The groups of the lines (its commands, and what
// a tool marked) fold under their headers: what is drawn are rows, and which
// line is in which is lib/model/logFold.ts. The header of the group one is in
// stays at the top, and the lines then go by whole.
import {
  memo,
  useCallback,
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type Ref,
} from 'react';
import { useQueries } from '@tanstack/react-query';
import { LOG_PAGE, logQ, pageGrows } from '../../lib/api/logs';
import type { LogGroup, LogLine, LogWindow } from '../../lib/api/types';
import type { LineRange } from '../../lib/model/pipelineSearch';
import { fold, headed, holds, keyOf, type RowAt } from '../../lib/model/logFold';
import {
  atEnd,
  blank,
  isAtEnd,
  lineAt,
  moved,
  PAD,
  roomFor,
  ROW,
  settle,
  whole,
  type Log,
  type Place,
} from '../../lib/model/logScroll';
import { countOf, type FoundLines } from '../../lib/model/logSearch';
import { human, num } from '../../lib/model/words';
import { useDrag } from '../../lib/drag';
import { pageWithDiffs, type Hunk } from '../../lib/diff';
import { paint, type Matcher } from '../../lib/paint';
import { markPainted } from '../../lib/perf';
import { Glyph } from '../glyphs';
import './LogView.css';

/** Rows drawn on each side of the window with `wrap`, to be measured before they are in view. */
const OVER = 12;
/** The height of a header under a finger: two rows. */
const TALL = 2 * ROW;
/** A header goes in with its group no deeper than this: groups may never end. */
const DEEPEST = 4;

export interface LogHandle {
  /** opens the groups the line is in */
  goTo: (line: number) => void;
  /** where a search begins: from the top of a log that stands there, down */
  searchFrom: (dir: 1 | -1) => number;
  /** With all the lines of the folded groups that it begins and ends at: their headers stand for them. */
  spread: (range: LineRange) => LineRange;
  /** What is over the log grew by so many pixels: the lines stay where they are on the screen. */
  grown: (by: number) => void;
  /** all of them; undefined of a log without groups */
  foldAll?: (shut: boolean) => void;
}

/** What is told of the after of a step in its header. */
export interface LogAfter {
  from: number;
  exit?: number;
  seconds?: number;
  failed: boolean;
}

/** A row by what it shows, whatever is folded: the number of a line, below 0 the header of the after there. */
const itemOf = ({ n, head }: RowAt) => (head?.kind === 'after' ? -n : n);
/** The first row in view, and its top. */
interface Spot {
  item: number;
  y: number;
}

export const pageOf = (line: number) => Math.floor((line - 1) / LOG_PAGE);

export function LogView({
  ref,
  stepId,
  lineCount,
  causeLine,
  groups,
  folding = true,
  after,
  failed = false,
  elapsed,
  found,
  start,
  selection,
  ticks,
  running = false,
  match,
  follow = false,
  onFollow,
  onLine,
  extending = false,
  wrap = false,
  compact = false,
}: {
  ref?: Ref<LogHandle>;
  stepId: number;
  lineCount: number;
  causeLine?: number;
  /** undefined: not known yet; then nothing folds by itself, now or later */
  groups?: LogGroup[];
  /** all are folded but where the reader is led, and what runs */
  folding?: boolean;
  after?: LogAfter;
  /** the last of its commands did */
  failed?: boolean;
  /** seconds since the step began, of one that runs */
  elapsed?: number;
  found?: FoundLines;
  start: number;
  selection?: LineRange;
  ticks: number[];
  running?: boolean;
  match?: Matcher;
  /** keep the last line in view as the log grows */
  follow?: boolean;
  onFollow?: (on: boolean) => void;
  /** a click on a line number; with Shift, to extend the selection */
  onLine: (n: number, extend: boolean) => void;
  /** the line picked next ends the range: a header does too */
  extending?: boolean;
  /** long lines go on in the next row */
  wrap?: boolean;
  /** a phone: the rows have no numbers, the first one is told in the corner */
  compact?: boolean;
}) {
  const outerRef = useRef<HTMLDivElement>(null);
  const boxRef = useRef<HTMLDivElement>(null);
  const [height, setHeight] = useState(600);
  /** as lines wrap by it, they are measured again */
  const [, setWidth] = useState(0);

  const afterFrom = after?.from;
  const heads = useMemo(() => headed(groups ?? [], afterFrom, lineCount), [groups, afterFrom, lineCount]);
  /** whether it is open, decided once: a group that is watched does not fold as it ends */
  const opened = useRef<Map<string, boolean>>(new Map());
  /** the headers there from the first: one that comes in the place of a line drawn is as high as that */
  const early = useRef<ReadonlySet<string>>(undefined);
  const isRed = useMemo(() => redOf(heads, failed, after?.failed ?? false), [heads, failed, after?.failed]);
  /** what failed last: of an after that did, or if the cause is not known */
  const lastRed = causeLine && !after?.failed ? undefined : heads.findLast((g) => isRed.has(g));
  const led = (g: LogGroup) =>
    !folding ||
    !!g.open ||
    (!!lastRed && g.from <= lastRed.from && g.to >= lastRed.to) ||
    holds(g, start) ||
    (!!causeLine && holds(g, causeLine)) ||
    (!!selection && holds(g, selection.from));
  const decided = useRef<LogGroup[]>(undefined);
  if (decided.current !== heads) {
    for (const g of heads)
      if (!opened.current.has(keyOf(g))) opened.current.set(keyOf(g), !groups || !!early.current || led(g));
    decided.current = heads;
  }
  early.current ??= new Set(groups ? heads.map(keyOf) : []);
  /** The groups came after the lines: these stay to the pixel till the log is moved, and no header is over them. */
  const loose = useRef(false);
  const known = useRef(!!groups);
  if (groups && !known.current) known.current = loose.current = true;
  const isOpen = (g: LogGroup) => !!opened.current.get(keyOf(g));
  const [version, setVersion] = useState(0);
  const rows = useMemo(() => fold(lineCount, heads, isOpen), [lineCount, heads, version]);
  const rowOf = (item: number) =>
    item < 0 ? (rows.rowOfHead('after' + -item) ?? rows.rowOf(-item)) : rows.rowOf(item);

  /** by item, of the rows drawn last */
  const heights = useRef<ReadonlyMap<number, number>>(new Map());
  const room = useRef(0);
  const logOf = (of: typeof rows): Log => ({
    lines: of.rows,
    height,
    high:
      wrap || compact
        ? (i) => {
            const row = of.at(i);
            const tall = compact && row.head && early.current!.has(keyOf(row.head));
            return (wrap ? heights.current.get(itemOf(row)) : undefined) ?? (tall ? TALL : ROW);
          }
        : () => ROW,
    get room() {
      return room.current;
    },
  });
  const log = useMemo(() => logOf(rows), [rows, height, wrap, compact]);
  // the line put in view is placed at 40% of the window, as the mockup has it;
  // on a phone higher, for what comes after it
  const spot = Math.round(height * (compact ? 0.25 : 0.4));
  /** What keeps its place as rows change their height and the window its size, till the user moves or picks a line. */
  const hold = useRef<number | 'end' | undefined>(follow ? 'end' : start);
  /** The line picked last: what comes with it, under the log or over it, does not hide it. */
  const picked = useRef<number | undefined>(undefined);
  const placeOf = ({ item, y }: Spot): Place => {
    const line = rowOf(item);
    // folded under a header since: that is there now
    return { line, y: rows.rows && itemOf(rows.at(line)) !== item ? Math.max(0, y) : y };
  };
  const spotOf = ({ line, y }: Place, of = rows): Spot => ({ item: itemOf(of.at(line)), y });
  const held = (now: Place): Place =>
    hold.current === undefined
      ? picked.current === undefined
        ? settle(now, log)
        : whole(settle(now, log), rowOf(picked.current), log)
      : hold.current === 'end'
        ? atEnd(log)
        : settle({ line: rowOf(hold.current), y: spot }, log);
  const [now, setNow] = useState<Spot>(() => spotOf(held({ line: 0, y: PAD })));
  const nowRef = useRef(now);
  nowRef.current = now;
  const at = placeOf(now);
  const here = () => placeOf(nowRef.current);

  /** The group whose header is at the top of the window, and the row that comes under it; then the lines go by whole. */
  const headAt = (p: Place): { top: number; stuck?: LogGroup; next: number } => {
    const none = { top: p.y, next: p.line };
    if (p.y > 0 || loose.current) return none;
    const over = compact ? TALL : ROW;
    let top = Math.floor(p.y / ROW) * ROW;
    let next = lineAt({ line: p.line, y: top }, over, log);
    if (!rows.at(next).within) return none;
    // a header is not cut by the one over it: it goes under it whole
    if (rows.at(next).head && next < rows.rows - 1) {
      let y = top;
      for (let i = p.line; i < next; i++) y += log.high(i);
      if (y < over) {
        top -= y + log.high(next) - over;
        next++;
      }
    }
    const stuck = rows.at(next).within;
    return stuck ? { top, stuck, next } : none;
  };
  const { top, stuck, next } = headAt(at);

  const onDrag = useRef<(dx: number, dy: number) => void>(() => {});
  const stopGlide = useDrag(boxRef, (dx, dy) => onDrag.current(dx, dy));

  useLayoutEffect(() => {
    const el = outerRef.current!;
    const measure = () => {
      setHeight(el.clientHeight);
      setWidth(el.clientWidth);
    };
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    measure();
    return () => ro.disconnect();
  }, []);
  // following: the tail stays in view as lines come
  useLayoutEffect(() => {
    if (follow) {
      hold.current = 'end';
      stopGlide();
    }
    // turned off; a step that ended is left at its end, which its last lines come to
    else if (running && hold.current === 'end') hold.current = undefined;
  }, [follow, running, lineCount, stopGlide]);
  // the place again, once the real heights are known: before it is painted
  const flowRef = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const flow = flowRef.current;
    if (flow) {
      const seen = new Map<number, number>();
      let over = 0;
      for (const row of flow.children as HTMLCollectionOf<HTMLElement>) {
        const item = Number(row.dataset.item);
        seen.set(item, row.offsetHeight);
        if (rowOf(item) < at.line) over += row.offsetHeight;
      }
      heights.current = seen;
      const real = headAt(at);
      flow.style.transform = `translateY(${real.top - over}px)`;
      if (real.stuck !== stuck || real.next !== next) setVersion((v) => v + 1);
    }
    // a log shorter than its window ends the field where it ends
    const spare = blank({ line: 0, y: PAD }, log);
    const outer = outerRef.current!;
    outer.classList.toggle('short', spare > 0);
    outer.style.gridTemplateRows = spare > 0 ? `${height - spare}px` : '';
    // the room goes as the log is moved back up
    room.current = Math.min(room.current, blank(at, log));
    const to = spotOf(held(at));
    if (to.item !== now.item || to.y !== now.y) setNow(to);
  });
  // a header or a link that had the focus and is not drawn any more, or is drawn at the top now
  const focused = useRef<HTMLElement>(undefined);
  useLayoutEffect(() => {
    const el = focused.current;
    if (!el || (el.isConnected && !el.closest('.under'))) return;
    const box = boxRef.current!;
    const same = box.querySelector<HTMLElement>(`:not(.under) > [data-head="${el.dataset.head}"]`);
    (same ?? box).focus({ preventScroll: true });
  });

  /** A move by the user: up, or anywhere but the end, stops following. */
  const glideTo = useCallback(
    (to: Place, keep?: number | 'end') => {
      hold.current = keep;
      picked.current = undefined;
      loose.current = false;
      // moves come faster than they are drawn
      nowRef.current = spotOf(to);
      setNow(nowRef.current);
      if (follow && !isAtEnd(to, log)) onFollow?.(false);
    },
    [follow, log, onFollow],
  );
  /** By anything but the finger, whose glide it ends. */
  const moveTo = useCallback(
    (to: Place, keep?: number | 'end') => {
      stopGlide();
      glideTo(to, keep);
    },
    [stopGlide, glideTo],
  );
  // the lines stay under the pointer: the next click is meant for one of them
  const pick = useCallback(
    (n: number, extend: boolean) => {
      if (hold.current !== 'end') hold.current = undefined;
      picked.current = n;
      onLine(n, extend);
    },
    [onLine],
  );
  const moveBy = (px: number) => moveTo(moved(here(), px, log));

  /** Its header stays where it is drawn. */
  const toggle = useRef<(g: LogGroup) => void>(() => {});
  toggle.current = (g) => {
    if (extending) return pick(g.from, true);
    const key = keyOf(g);
    const row = rows.rowOfHead(key)!;
    let y = top;
    for (let i = at.line; i < row; i++) y += log.high(i);
    if (row < at.line || g === stuck) y = 0;
    opened.current.set(key, !isOpen(g));
    const after = fold(lineCount, heads, isOpen);
    const then = logOf(after);
    const to = { line: after.rowOfHead(key)!, y };
    room.current = roomFor(to, then);
    stopGlide();
    hold.current = picked.current = undefined;
    if (follow) onFollow?.(false);
    setVersion((v) => v + 1);
    setNow(spotOf(settle(to, then), after));
  };
  const onToggle = useCallback((g: LogGroup) => toggle.current(g), []);
  const openAll = (open: (g: LogGroup) => boolean) => {
    for (const g of heads) opened.current.set(keyOf(g), open(g));
    if (hold.current !== 'end') hold.current = picked.current = undefined;
    stopGlide();
    setVersion((v) => v + 1);
  };
  const wasFolding = useRef(folding);
  useLayoutEffect(() => {
    if (wasFolding.current !== folding) openAll(led);
    wasFolding.current = folding;
  });
  // the cause of a step that failed just now, or was found just now
  const knownCause = useRef(causeLine);
  useLayoutEffect(() => {
    if (causeLine && knownCause.current !== causeLine) reveal(causeLine);
    knownCause.current = causeLine;
  });
  const reveal = (line: number) => {
    const shut = heads.filter((g) => holds(g, line) && !isOpen(g));
    for (const g of shut) opened.current.set(keyOf(g), true);
    if (shut.length) setVersion((v) => v + 1);
  };

  // the wheel is applied once per frame however many events come
  const wheel = useRef(0);
  const frame = useRef(0);
  const applyWheel = useRef(() => {});
  applyWheel.current = () => {
    frame.current = 0;
    const d = wheel.current;
    wheel.current = 0;
    moveBy(d);
  };
  const onWheel = (e: React.WheelEvent) => {
    wheel.current += e.deltaMode === 1 ? e.deltaY * ROW : e.deltaMode === 2 ? e.deltaY * height : e.deltaY;
    if (!frame.current) frame.current = requestAnimationFrame(() => applyWheel.current());
  };
  useEffect(() => () => cancelAnimationFrame(frame.current), []);

  // a finger; sideways, the text of the rows goes under their edge
  const aside = useRef(0);
  const goAside = (x: number) => {
    aside.current = x;
    boxRef.current!.style.setProperty('--aside', `${-x}px`);
  };
  onDrag.current = (dx, dy) => {
    if (dy) return glideTo(moved(here(), dy, log));
    if (wrap) return;
    // as far as the longest line in view goes; one gone beyond that by its own length stays
    let most = 0;
    const text = document.createRange();
    for (const x of boxRef.current!.querySelectorAll('.x')) {
      text.selectNodeContents(x);
      most = Math.max(most, Math.ceil(text.getBoundingClientRect().width) - x.clientWidth);
    }
    goAside(Math.max(0, Math.min(Math.max(most, dx < 0 ? aside.current : 0), aside.current + dx)));
  };
  useEffect(() => goAside(0), [wrap]);

  const onKey = (e: React.KeyboardEvent) => {
    // of a header
    if (e.target !== e.currentTarget && (e.key === ' ' || e.key === 'Enter')) return;
    const step: Record<string, number> = {
      ArrowDown: ROW,
      ArrowUp: -ROW,
      PageDown: height - ROW,
      PageUp: -(height - ROW),
      ' ': height - ROW,
    };
    if (e.key in step) {
      e.preventDefault();
      moveBy(step[e.key]!);
    } else if (e.key === 'Home') moveTo(settle({ line: 0, y: PAD }, log));
    else if (e.key === 'End') {
      moveTo(atEnd(log), 'end');
      if (running) onFollow?.(true);
    }
  };

  useImperativeHandle(ref, () => ({
    goTo: (line: number) => {
      reveal(line);
      moveTo(here(), line);
    },
    searchFrom: (dir) => {
      const p = here();
      if (dir === 1 && p.y > 0) return 0;
      const { n, head } = rows.at(lineAt(p, spot + PAD, log));
      // what is folded there is gone through too
      if (head && dir === -1 && !isOpen(head)) return head.to + 1;
      return head?.kind === 'after' && dir === 1 ? n - 1 : n;
    },
    grown: (by) => {
      // measured: heights are rounded, and it may have lost a pixel less than the other took
      const left = { ...log, height: outerRef.current!.clientHeight, room: 0 };
      setHeight(left.height);
      // one at its end is put there again; one that fits its window has its first line at the top
      if (hold.current === 'end' || blank({ line: 0, y: PAD }, left) > 0) return;
      hold.current = undefined;
      // no header at the top, by which the lines go by whole, till the log is moved
      loose.current = true;
      const to = { line: at.line, y: top - by };
      // with the blank at the foot that lines gone by whole leave
      room.current = blank(to, left);
      setNow(spotOf(settle(to, { ...left, room: room.current })));
    },
    spread: ({ from, to }) => {
      const at = (n: number) => rows.at(rowOf(n)).head;
      const [a, z] = [at(from), at(to)];
      return {
        from: a && !isOpen(a) ? Math.min(from, a.from) : from,
        to: z && !isOpen(z) ? Math.max(to, z.to) : to,
      };
    },
    foldAll: heads.length ? (shut) => openAll(() => !shut) : undefined,
  }));

  const first = Math.max(0, at.line - (wrap ? OVER : 0));
  const count = Math.ceil(height / ROW) + 2;
  const last = Math.min(rows.rows, at.line + count + (wrap ? OVER : 0));
  const drawn: RowAt[] = [];
  for (let i = first; i < last; i++) drawn.push(rows.at(i));
  // the pages of the lines on screen, and of those a page away so that scrolling finds them ready
  const wanted = new Set<number>();
  const want = ({ n, head }: RowAt) => !head && wanted.add(pageOf(n));
  drawn.forEach(want);
  for (const far of [LOG_PAGE / 2, LOG_PAGE]) {
    if (first > 0) want(rows.at(Math.max(0, first - far)));
    if (last < rows.rows) want(rows.at(Math.min(rows.rows - 1, last - 1 + far)));
  }
  const pages = [...wanted].sort((a, b) => a - b);
  const results = useQueries({
    queries: pages.map((p) => ({
      ...logQ.page(stepId, p),
      // of a running step, until it has all its lines: also when it is not the last any more
      refetchInterval: ({ state: { data } }: { state: { data?: LogWindow } }) =>
        running && (!data || pageGrows(data)) ? 3000 : (false as const),
    })),
  });
  const byPage = new Map<number, LogLine[]>();
  let open: Hunk | undefined;
  results.forEach((r, i) => {
    if (!r.data) return;
    const page = pageWithDiffs(r.data.lines, open);
    open = page.open;
    byPage.set(pages[i]!, page.lines);
  });
  const textOf = (n: number): LogLine | undefined => {
    const lines = byPage.get(pageOf(n));
    if (!lines) return undefined;
    const i = n - 1 - pageOf(n) * LOG_PAGE;
    return lines[i]?.n === n ? lines[i] : lines.find((l) => l.n === n);
  };

  const draw = (row: RowAt, y: number | undefined, up = false) => {
    const { n, head } = row;
    const item = itemOf(row);
    if (!head) {
      const sel = !!selection && n >= selection.from && n <= selection.to;
      return (
        <Row
          key={item}
          n={n}
          y={y}
          line={textOf(n)}
          hit={n === causeLine}
          sel={sel}
          edge={sel ? (n === selection.from ? 1 : 0) | (n === selection.to ? 2 : 0) : 0}
          match={match}
          onLine={pick}
        />
      );
    }
    const shut = !isOpen(head);
    const to = shut ? Math.max(n, head.to) : n;
    // the after has no line of its own
    const sel = !!selection && (shut || head.kind !== 'after') && selection.from <= to && selection.to >= n;
    const own = head.kind === 'after' ? after : undefined;
    const ran = own ? own.seconds : (head.duration_s ?? (head.open && elapsed ? elapsed - head.t_s : undefined));
    return (
      <Head
        key={item}
        group={head}
        y={y}
        up={up}
        under={!up && head === stuck}
        slim={!early.current!.has(keyOf(head))}
        shut={shut}
        depth={row.depth}
        red={isRed.has(head)}
        hit={!!causeLine && (shut ? causeLine >= n && causeLine <= to : causeLine === n && !own)}
        sel={sel}
        edge={sel ? (selection.from >= n ? 1 : 0) | (selection.to <= to ? 2 : 0) : 0}
        exit={own?.exit}
        ran={ran === undefined ? '' : ran < 1 ? '<1s' : human(ran)}
        found={shut ? foundIn(found, head) : ''}
        match={match}
        onLine={pick}
        onToggle={onToggle}
      />
    );
  };
  const list = [];
  let y = top;
  const stuckRow = stuck && rows.rowOfHead(keyOf(stuck))!;
  drawn.forEach((row, i) => {
    // it is drawn at the top; among rows as high as their text it keeps its room
    if (wrap || first + i !== stuckRow) list.push(draw(row, wrap ? undefined : y));
    if (!wrap) y += log.high(first + i);
  });
  const above = stuck && draw(rows.at(stuckRow!), 0, true);
  if (!wrap && above) list.unshift(above);

  // the budget: the cause line drawn with its text after the log is opened
  const topRow = rows.rows ? rows.at(next) : undefined;
  const causeRow = causeLine ? rows.rowOf(causeLine) : -1;
  const causeReady = causeRow >= first && causeRow < last && (!!rows.at(causeRow).head || !!textOf(causeLine!));
  const markedCause = useRef(false);
  useEffect(() => {
    if (causeReady && !markedCause.current) {
      markedCause.current = true;
      markPainted('log:cause-visible');
    }
  }, [causeReady]);

  // the minimap: the whole log in the column's height
  const mmRef = useRef<HTMLDivElement>(null);
  const [mmH, setMmH] = useState(600);
  useLayoutEffect(() => {
    const el = mmRef.current!;
    const ro = new ResizeObserver(() => setMmH(el.clientHeight));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  // in rows, as if none wrapped: what is not drawn is not measured
  const rowsOver = (p: Place) => p.line * ROW + PAD - (p.y * ROW) / log.high(p.line);
  const total = rowsOver(atEnd(log));
  const thumbH = Math.max(8, Math.min(1, height / (rows.rows * ROW + 2 * PAD)) * mmH);
  const thumbTop = total > 0 ? Math.min(1, rowsOver(at) / total) * (mmH - thumbH) : 0;
  const pct = (n: number) => (rows.rowOf(n) / Math.max(1, rows.rows)) * (mmH - 4);
  const drag = (e: React.PointerEvent) => {
    if (e.type === 'pointerdown') (e.target as HTMLElement).setPointerCapture(e.pointerId);
    else if (!(e.buttons & 1)) return;
    const r = mmRef.current!.getBoundingClientRect();
    const f = Math.min(1, Math.max(0, (e.clientY - r.top - thumbH / 2) / Math.max(1, r.height - thumbH)));
    if (f === 1) return moveTo(atEnd(log), 'end');
    const over = Math.round(f * total) - PAD;
    const line = Math.max(0, Math.floor(over / ROW));
    moveTo(settle({ line, y: line * ROW - over }, log));
  };

  return (
    <div className="logw" ref={outerRef}>
      <div
        className={'log' + (wrap ? ' wrap' : '')}
        ref={boxRef}
        tabIndex={0}
        onWheel={onWheel}
        onKeyDown={onKey}
        onFocus={(e) => (focused.current = e.target.matches('[data-head], a') ? e.target : undefined)}
        onBlur={(e) => {
          focused.current = undefined;
          // the browser had brought a link beyond the edge into view
          e.target.closest('.x')?.scrollTo(0, 0);
        }}
        data-testid="log"
        aria-label="Log"
        role="log"
      >
        {wrap ? (
          <>
            {above}
            <div className="flow" ref={flowRef}>
              {list}
            </div>
          </>
        ) : (
          list
        )}
        {compact && !topRow?.head && (
          <span className={'at' + (stuck ? ' low' : '')} aria-hidden="true" data-testid="first-line">
            {num(topRow?.n ?? 1)}
          </span>
        )}
      </div>
      <div
        className="mm"
        ref={mmRef}
        onPointerDown={drag}
        onPointerMove={drag}
        // a browser gives a tap to what takes one near the finger: without this to the line beside the map
        onClick={() => {}}
        title="The whole log: causes and where you are"
        data-testid="minimap"
      >
        {ticks.map((n) => (
          <i key={n} style={{ top: pct(n) }} />
        ))}
        {selection && (
          <i
            className="s"
            style={{ top: pct(selection.from), height: Math.max(2, pct(selection.to) - pct(selection.from)) }}
          />
        )}
        {causeLine && <i className="c" style={{ top: pct(causeLine) - 1 }} />}
        <i className="w" style={{ top: thumbTop, height: thumbH }} />
      </div>
    </div>
  );
}

/** m:ss of seconds since the step started. */
function ts(s: number): string {
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

function LineNumber({ n, onLine }: { n: number; onLine: (n: number, extend: boolean) => void }) {
  return (
    <span
      className="n"
      role="button"
      title="Select this line; Shift-click to select a range"
      // Shift-click selects lines, not text
      onMouseDown={(e) => e.shiftKey && e.preventDefault()}
      onClick={(e) => onLine(n, e.shiftKey)}
    >
      {n}
    </span>
  );
}

/** "3 found" of a group; "3+ found" of one gone through in part. */
function foundIn(found: FoundLines | undefined, g: LogGroup): string {
  const n = found ? countOf(found, g.kind === 'after' ? g.from : g.from + 1, g.to) : 0;
  return n ? `${num(n)}${found!.to && found!.to < g.to ? '+' : ''} found` : '';
}

/** The headers of what failed: the last command, of the step and of its after. */
function redOf(heads: LogGroup[], failed: boolean, afterFailed: boolean): Set<LogGroup> {
  const red = new Set<LogGroup>();
  const at = heads.findIndex((g) => g.kind === 'after');
  const last = (of: LogGroup[]) => of.findLast((g) => g.kind === 'command');
  const own = last(at < 0 ? heads : heads.slice(0, at));
  if (failed && own) red.add(own);
  if (afterFailed && at >= 0) {
    red.add(heads[at]!);
    const inAfter = last(heads.slice(at));
    if (inAfter) red.add(inAfter);
  }
  return red;
}

/** The header of a group: its first line, or of the after a row more. The title is of the log: drawn as text. */
const Head = memo(function Head({
  group: g,
  y,
  up,
  under,
  slim,
  shut,
  depth,
  red,
  hit,
  sel,
  edge,
  exit,
  ran,
  found,
  match,
  onLine,
  onToggle,
}: {
  group: LogGroup;
  y?: number;
  /** at the top of the window, over the rows */
  up: boolean;
  /** the same, where it would be */
  under: boolean;
  /** as high as the line that was in its place */
  slim: boolean;
  shut: boolean;
  depth: number;
  red: boolean;
  /** the cause is in it, folded, or is it */
  hit: boolean;
  sel: boolean;
  edge: number;
  exit?: number;
  /** its time */
  ran: string;
  found: string;
  match?: Matcher;
  onLine: (n: number, extend: boolean) => void;
  onToggle: (g: LogGroup) => void;
}) {
  const after = g.kind === 'after';
  const lines = Math.max(0, g.to - g.from + (after ? 1 : 0));
  const cls =
    'ln gh' +
    (up ? ' up' : '') +
    (under ? ' under' : '') +
    (slim ? ' slim' : '') +
    (red ? ' bad' : '') +
    (hit ? ' hit' : '') +
    (sel ? ' sel' : '') +
    (edge & 1 ? ' sel-a' : '') +
    (edge & 2 ? ' sel-z' : '');
  return (
    <div
      className={cls}
      style={
        {
          '--d': Math.min(DEEPEST, depth),
          transform: y === undefined ? undefined : `translateY(${y}px)`,
        } as React.CSSProperties
      }
      data-n={after ? undefined : g.from}
      data-item={after ? -g.from : g.from}
    >
      {after ? <span className="n" /> : <LineNumber n={g.from} onLine={onLine} />}
      <button
        type="button"
        className="gt"
        aria-expanded={!shut}
        title={after ? 'Commands of this step that run when its own end, whatever the result' : g.title}
        onClick={() => onToggle(g)}
        data-head={under ? undefined : keyOf(g)}
      >
        <i aria-hidden="true">{shut ? '▶' : '▼'}</i>
        <span className="gn">{paint({ text: g.title }, match, false)}</span>
        <span className="gm">
          {hit && (
            <span className="gc">
              <Glyph kind="cause" size={12} />
              First cause
            </span>
          )}{' '}
          {found && <b>{found}</b>}{' '}
          {exit !== undefined && <span className={exit ? 'bad-exit' : undefined}>exit {exit}</span>}{' '}
          {lines > 0 && (
            <span className="nl">
              {num(lines)} {lines === 1 ? 'line' : 'lines'}
            </span>
          )}{' '}
          <span className="of">{ran}</span>
        </span>
      </button>
    </div>
  );
});

// Log text is data: drawn as text, never as markup (lib/paint.tsx).
const Row = memo(function Row({
  n,
  y,
  line,
  hit,
  sel,
  edge,
  match,
  onLine,
}: {
  n: number;
  /** undefined: it stands under the one before */
  y?: number;
  line?: LogLine;
  hit: boolean;
  sel: boolean;
  /** 1: the first line of the selection, 2: its last, 3: both */
  edge: number;
  match?: Matcher;
  onLine: (n: number, extend: boolean) => void;
}) {
  const cls =
    'ln' +
    (hit ? ' hit' : '') +
    (sel ? ' sel' : '') +
    (edge & 1 ? ' sel-a' : '') +
    (edge & 2 ? ' sel-z' : '') +
    (line ? '' : ' wait');
  return (
    <div
      className={cls}
      style={y === undefined ? undefined : { transform: `translateY(${y}px)` }}
      data-n={n}
      data-item={n}
    >
      <LineNumber n={n} onLine={onLine} />
      <span className="tm">{line ? ts(line.t_s) : ''}</span>
      <span className="x">{line ? paint(line, match) : '·'}</span>
      {hit && (
        <span className="badge">
          <Glyph kind="cause" size={12} />
          First cause
        </span>
      )}
    </div>
  );
});
