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
// scrolling up turns it off.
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
import { LOG_PAGE, logQ } from '../../lib/api/logs';
import type { LogLine } from '../../lib/api/types';
import type { LineRange } from '../../lib/model/pipelineSearch';
import {
  atEnd,
  isAtEnd,
  lineAt,
  moved,
  PAD,
  ROW,
  settle,
  whole,
  type Log,
  type Place,
} from '../../lib/model/logScroll';
import { num } from '../../lib/model/words';
import { useDrag } from '../../lib/drag';
import { paint, type Matcher } from '../../lib/paint';
import { markPainted } from '../../lib/perf';
import { Glyph } from '../glyphs';
import './LogView.css';

/** Rows drawn on each side of the window with `wrap`, to be measured before they are in view. */
const OVER = 12;

export interface LogHandle {
  goTo: (line: number) => void;
  centerLine: () => number;
}

export const pageOf = (line: number) => Math.floor((line - 1) / LOG_PAGE);

export function LogView({
  ref,
  stepId,
  lineCount,
  causeLine,
  afterLine,
  start,
  selection,
  ticks,
  running = false,
  match,
  follow = false,
  onFollow,
  onLine,
  wrap = false,
  compact = false,
}: {
  ref?: Ref<LogHandle>;
  stepId: number;
  lineCount: number;
  causeLine?: number;
  /** the first line of the after of the step */
  afterLine?: number;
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
  /** long lines go on in the next row */
  wrap?: boolean;
  /** a phone: the rows have no numbers, the first one is told in the corner */
  compact?: boolean;
}) {
  const boxRef = useRef<HTMLDivElement>(null);
  const [height, setHeight] = useState(600);
  /** as lines wrap by it, they are measured again */
  const [, setWidth] = useState(0);
  /** by line, of the rows drawn last */
  const heights = useRef<ReadonlyMap<number, number>>(new Map());
  const log: Log = useMemo(
    () => ({ lines: lineCount, height, high: wrap ? (i: number) => heights.current.get(i) ?? ROW : () => ROW }),
    [lineCount, height, wrap],
  );
  // the line put in view is placed at 40% of the window, as the mockup has it;
  // on a phone higher, for what comes after it
  const spot = Math.round(height * (compact ? 0.25 : 0.4));
  /** What keeps its place as rows change their height and the window its size, till the user moves or picks a line. */
  const hold = useRef<number | 'end' | undefined>(follow ? 'end' : start - 1);
  /** The line picked last: what comes with it, under the log or over it, does not hide it. */
  const picked = useRef<number | undefined>(undefined);
  const held = (now: Place): Place =>
    hold.current === undefined
      ? picked.current === undefined
        ? settle(now, log)
        : whole(settle(now, log), picked.current, log)
      : hold.current === 'end'
        ? atEnd(log)
        : settle({ line: hold.current, y: spot }, log);
  const [at, setAt] = useState<Place>(() => held({ line: 0, y: PAD }));
  const atRef = useRef(at);
  atRef.current = at;

  const onDrag = useRef<(dx: number, dy: number) => void>(() => {});
  const stopGlide = useDrag(boxRef, (dx, dy) => onDrag.current(dx, dy));

  useLayoutEffect(() => {
    const el = boxRef.current!;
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
        const i = Number(row.dataset.n) - 1;
        seen.set(i, row.offsetHeight);
        if (i < at.line) over += row.offsetHeight;
      }
      heights.current = seen;
      flow.style.transform = `translateY(${at.y - over}px)`;
    }
    const to = held(at);
    if (to.line !== at.line || to.y !== at.y) setAt(to);
  });

  /** A move by the user: up, or anywhere but the end, stops following. */
  const glideTo = useCallback(
    (to: Place, keep?: number | 'end') => {
      hold.current = keep;
      picked.current = undefined;
      // moves come faster than they are drawn
      atRef.current = to;
      setAt(to);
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
      picked.current = n - 1;
      onLine(n, extend);
    },
    [onLine],
  );
  const moveBy = (px: number) => moveTo(moved(atRef.current, px, log));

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
    if (dy) return glideTo(moved(atRef.current, dy, log));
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

  useImperativeHandle(
    ref,
    () => ({
      goTo: (line: number) => moveTo(settle({ line: line - 1, y: spot }, log), line - 1),
      centerLine: () => lineAt(atRef.current, spot + PAD, log) + 1,
    }),
    [spot, log, moveTo],
  );

  const first = Math.max(0, at.line - (wrap ? OVER : 0));
  const count = Math.ceil(height / ROW) + 2;
  const last = Math.min(lineCount, at.line + count + (wrap ? OVER : 0));
  // the pages on screen, and one each side so that scrolling finds them ready
  const pages: number[] = [];
  for (let p = Math.max(0, pageOf(first + 1) - 1); p <= pageOf(Math.max(1, last)) + 1; p++) {
    if (p * LOG_PAGE < lineCount) pages.push(p);
  }
  // of a running step, the last page still grows: it is asked again
  const lastPage = pageOf(Math.max(1, lineCount));
  const results = useQueries({
    queries: pages.map((p) => {
      const tail = running && p >= lastPage;
      return { ...logQ.page(stepId, p, tail), refetchInterval: tail ? 3000 : (false as const) };
    }),
  });
  const byPage = new Map<number, LogLine[]>();
  results.forEach((r, i) => r.data && byPage.set(pages[i]!, r.data.lines));
  const textOf = (n: number): LogLine | undefined => {
    const lines = byPage.get(pageOf(n));
    if (!lines) return undefined;
    const i = n - 1 - pageOf(n) * LOG_PAGE;
    return lines[i]?.n === n ? lines[i] : lines.find((l) => l.n === n);
  };

  const rows = [];
  for (let i = first; i < last; i++) {
    const n = i + 1;
    const inSel = !!selection && n >= selection.from && n <= selection.to;
    rows.push(
      <Row
        key={n}
        n={n}
        y={wrap ? undefined : at.y + (i - at.line) * ROW}
        line={textOf(n)}
        hit={n === causeLine}
        after={n === afterLine}
        sel={inSel}
        edge={inSel ? (n === selection.from ? 1 : 0) | (n === selection.to ? 2 : 0) : 0}
        match={match}
        onLine={pick}
      />,
    );
  }

  // the budget: the cause line drawn with its text after the log is opened
  const causeReady = causeLine !== undefined && causeLine > first && causeLine <= last && !!textOf(causeLine);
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
  const thumbH = Math.max(8, Math.min(1, height / (lineCount * ROW + 2 * PAD)) * mmH);
  const thumbTop = total > 0 ? Math.min(1, rowsOver(at) / total) * (mmH - thumbH) : 0;
  const pct = (n: number) => ((n - 1) / Math.max(1, lineCount)) * (mmH - 4);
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
    <div className="logw">
      <div
        className={'log' + (wrap ? ' wrap' : '')}
        ref={boxRef}
        tabIndex={0}
        onWheel={onWheel}
        onKeyDown={onKey}
        data-testid="log"
        aria-label="Log"
        role="log"
      >
        {wrap ? (
          <div className="flow" ref={flowRef}>
            {rows}
          </div>
        ) : (
          rows
        )}
        {compact && (
          <span className="at" aria-hidden="true" data-testid="first-line">
            {num(at.line + 1)}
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
            style={{ top: pct(selection.from), height: Math.max(2, pct(selection.to + 1) - pct(selection.from)) }}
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

// Log text is data: drawn as text, never as markup, with a few colors for
// what MTR, gtest and diffs print.

const ERR = /error|mismatch|fatal/i;

const Row = memo(function Row({
  n,
  y,
  line,
  hit,
  after,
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
  after: boolean;
  sel: boolean;
  /** 1: the first line of the selection, 2: its last, 3: both */
  edge: number;
  match?: Matcher;
  onLine: (n: number, extend: boolean) => void;
}) {
  const err = !!line && ERR.test(line.text) && !line.text.startsWith('-') && !line.text.startsWith('+');
  const cls =
    'ln' +
    (hit ? ' hit' : '') +
    (after ? ' aft' : '') +
    (sel ? ' sel' : '') +
    (edge & 1 ? ' sel-a' : '') +
    (edge & 2 ? ' sel-z' : '') +
    (err ? ' err' : '') +
    (line ? '' : ' wait');
  return (
    <div className={cls} style={y === undefined ? undefined : { transform: `translateY(${y}px)` }} data-n={n}>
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
      <span className="tm">{line ? ts(line.t_s) : ''}</span>
      <span className="x">{line ? paint(line.text, match) : '·'}</span>
      {after && !hit && <span className="badge">after:</span>}
      {hit && (
        <span className="badge">
          <Glyph kind="cause" size={12} />
          First cause
        </span>
      )}
    </div>
  );
});
