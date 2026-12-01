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

// The log window. A log of millions of lines (the "300 MB" fixture has 2.6M)
// does not fit a scrolling element: browsers cap its height near 33M px, and
// 2.6M lines of 22 px are 57M. So the view keeps its own position in line
// space and draws only the rows on screen; the wheel, the keys and the
// minimap move it. Lines come in pages of LOG_PAGE from the log window API,
// fetched as they come into view and cached by TanStack Query.
import { memo, useCallback, useEffect, useImperativeHandle, useLayoutEffect, useRef, useState, type Ref } from 'react';
import { useQueries } from '@tanstack/react-query';
import { LOG_PAGE, q } from '../../lib/api/client';
import type { LogLine } from '../../lib/api/types';
import { markPainted } from '../../lib/perf';
import { Glyph } from '../glyphs';
import './LogView.css';

const ROW = 22;
const PAD = 6;

export interface LogHandle {
  goTo: (line: number) => void;
  centerLine: () => number;
}

const pageOf = (line: number) => Math.floor((line - 1) / LOG_PAGE);

export function LogView({
  ref,
  stepId,
  lineCount,
  causeLine,
  start,
  selected,
  ticks,
  running = false,
  grep,
  onSelect,
}: {
  ref?: Ref<LogHandle>;
  stepId: number;
  lineCount: number;
  causeLine?: number;
  start: number;
  selected?: number;
  ticks: number[];
  running?: boolean;
  grep: string;
  onSelect: (n: number) => void;
}) {
  const boxRef = useRef<HTMLDivElement>(null);
  const [height, setHeight] = useState(600);
  const total = Math.max(0, lineCount * ROW + 2 * PAD - height);
  // the line put in view is placed at 40% of the window, as the mockup has it
  const topFor = useCallback(
    (line: number) => Math.min(total, Math.max(0, (line - 1) * ROW + PAD - Math.round(height * 0.4))),
    [total, height],
  );
  const [top, setTop] = useState(() => topFor(start));
  const placed = useRef(false);

  useLayoutEffect(() => {
    const el = boxRef.current!;
    const ro = new ResizeObserver(() => setHeight(el.clientHeight));
    ro.observe(el);
    setHeight(el.clientHeight);
    return () => ro.disconnect();
  }, []);
  // once the real height is known, place the start line again
  useLayoutEffect(() => {
    if (!placed.current && height !== 600) {
      placed.current = true;
      setTop(topFor(start));
    }
  }, [height, start, topFor]);

  const clamp = useCallback((t: number) => Math.min(total, Math.max(0, t)), [total]);

  // the wheel is applied once per frame however many events come
  const wheel = useRef(0);
  const frame = useRef(0);
  const onWheel = (e: React.WheelEvent) => {
    wheel.current += e.deltaMode === 1 ? e.deltaY * ROW : e.deltaMode === 2 ? e.deltaY * height : e.deltaY;
    if (!frame.current)
      frame.current = requestAnimationFrame(() => {
        frame.current = 0;
        const d = wheel.current;
        wheel.current = 0;
        setTop((t) => clamp(t + d));
      });
  };
  useEffect(() => () => cancelAnimationFrame(frame.current), []);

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
      setTop((t) => clamp(t + step[e.key]!));
    } else if (e.key === 'Home') setTop(0);
    else if (e.key === 'End') setTop(total);
  };

  useImperativeHandle(
    ref,
    () => ({
      goTo: (line: number) => setTop(topFor(line)),
      centerLine: () => Math.floor((top + height * 0.4) / ROW) + 1,
    }),
    [topFor, top, height],
  );

  const first = Math.max(0, Math.floor((top - PAD) / ROW));
  const count = Math.ceil(height / ROW) + 2;
  const last = Math.min(lineCount, first + count);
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
      return { ...q.logPage(stepId, p, tail), refetchInterval: tail ? 3000 : (false as const) };
    }),
  });
  const byPage = new Map<number, LogLine[]>();
  results.forEach((r, i) => r.data && byPage.set(pages[i]!, r.data.lines));
  const lineAt = (n: number): LogLine | undefined => {
    const lines = byPage.get(pageOf(n));
    if (!lines) return undefined;
    const i = n - 1 - pageOf(n) * LOG_PAGE;
    return lines[i]?.n === n ? lines[i] : lines.find((l) => l.n === n);
  };

  const rows = [];
  for (let i = first; i < last; i++) {
    const n = i + 1;
    rows.push(
      <Row
        key={n}
        n={n}
        y={i * ROW + PAD - top}
        line={lineAt(n)}
        hit={n === causeLine}
        sel={n === selected}
        grep={grep}
        onSelect={onSelect}
      />,
    );
  }

  // the budget: the cause line drawn with its text after the log is opened
  const causeReady = causeLine !== undefined && causeLine > first && causeLine <= last && !!lineAt(causeLine);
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
  const full = lineCount * ROW + 2 * PAD;
  const thumbH = Math.max(8, (height / full) * mmH);
  const thumbTop = full > height ? (top / (full - height)) * (mmH - thumbH) : 0;
  const pct = (n: number) => ((n - 1) / Math.max(1, lineCount)) * (mmH - 4);
  const drag = (e: React.PointerEvent) => {
    if (e.type === 'pointerdown') (e.target as HTMLElement).setPointerCapture(e.pointerId);
    else if (!(e.buttons & 1)) return;
    const r = mmRef.current!.getBoundingClientRect();
    const f = Math.min(1, Math.max(0, (e.clientY - r.top - thumbH / 2) / Math.max(1, r.height - thumbH)));
    setTop(clamp(Math.round(f * total)));
  };

  return (
    <div className="logw">
      <div
        className="log"
        ref={boxRef}
        tabIndex={0}
        onWheel={onWheel}
        onKeyDown={onKey}
        data-testid="log"
        aria-label="Log"
        role="log"
      >
        {rows}
      </div>
      <div
        className="mm"
        ref={mmRef}
        onPointerDown={drag}
        onPointerMove={drag}
        title="The whole log: causes and where you are"
        data-testid="minimap"
      >
        {ticks.map((n) => (
          <i key={n} style={{ top: pct(n) }} />
        ))}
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
const PASS = /\[ (pass|ok|OK) \]/;
const FAIL = /\[ (fail|FAILED) \]|\[  FAILED  \]/;

export function paint(text: string, grep: string): React.ReactNode {
  if (grep) {
    const lower = text.toLowerCase();
    const g = grep.toLowerCase();
    const i = lower.indexOf(g);
    if (i >= 0)
      return (
        <>
          {text.slice(0, i)}
          <mark>{text.slice(i, i + g.length)}</mark>
          {text.slice(i + g.length)}
        </>
      );
  }
  const f = FAIL.exec(text);
  if (f)
    return (
      <>
        {text.slice(0, f.index)}
        <span className="f">{f[0]}</span>
        {text.slice(f.index + f[0].length)}
      </>
    );
  const p = PASS.exec(text);
  if (p)
    return (
      <>
        {text.slice(0, p.index)}
        <span className="p">{p[0]}</span>
        {text.slice(p.index + p[0].length)}
      </>
    );
  if (text.startsWith('@@')) return <span className="hk">{text}</span>;
  if (text.startsWith('-') && !text.startsWith('---')) return <span className="rm">{text}</span>;
  if (text.startsWith('+') && !text.startsWith('+++')) return <span className="ad">{text}</span>;
  return text;
}

const ERR = /error|mismatch|fatal/i;

const Row = memo(function Row({
  n,
  y,
  line,
  hit,
  sel,
  grep,
  onSelect,
}: {
  n: number;
  y: number;
  line?: LogLine;
  hit: boolean;
  sel: boolean;
  grep: string;
  onSelect: (n: number) => void;
}) {
  const err = !!line && ERR.test(line.text) && !line.text.startsWith('-') && !line.text.startsWith('+');
  return (
    <div
      className={'ln' + (hit ? ' hit' : sel ? ' sel' : '') + (err ? ' err' : '') + (line ? '' : ' wait')}
      style={{ transform: `translateY(${y}px)` }}
      data-n={n}
    >
      <span className="n" onClick={() => onSelect(n)}>
        {n}
      </span>
      <span className="tm">{line ? ts(line.t_s) : ''}</span>
      <span className="x">{line ? paint(line.text, grep) : '·'}</span>
      {hit && (
        <span className="badge">
          <Glyph kind="cause" size={12} />
          First cause
        </span>
      )}
    </div>
  );
});
