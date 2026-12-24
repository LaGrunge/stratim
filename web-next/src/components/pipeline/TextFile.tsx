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

// A text file a step kept, read in place (Files.tsx opens it, and loads this
// then): from its start or its end, around a line, or the lines that match a
// search. It comes in windows as it is scrolled, either way. The lines of a large
// file are not counted for it, so there is no map of it, as the log has: those
// read from its end are numbered from there, until something counted them.
import {
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
  type RefObject,
} from 'react';
import { useInfiniteQuery } from '@tanstack/react-query';
import type { TextLine } from '../../lib/api/types';
import { withDiffs } from '../../lib/diff';
import { paint, type Matcher } from '../../lib/paint';
import { matcher, type LogQuery } from '../../lib/model/logSearch';
import { bytes, type OutputRef } from '../../lib/model/outputs';
import {
  again,
  askAfter,
  askBefore,
  endOf,
  firstAsk,
  foundText,
  linesOf,
  numberOf,
  readText,
  type Place,
} from '../../lib/model/textFile';
import { num } from '../../lib/model/words';
import { useShortcuts } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { Icon } from '../glyphs';
import { Copy, Download, Path } from './FileParts';
import { FileDetails } from './Files';
import './TextFile.css';

const START = { from: 1 };
const END = { from: -200 };
/** A place one went to. Of each turn it is read anew: what was read of the one before may begin elsewhere by now. */
type Turn<P extends Place = Place> = P & { turn: number };
/** The windows that are drawn: one more takes the place of the one farthest from it. */
const WINDOWS = 25;

export default function TextFile({
  o,
  path,
  attempts,
  ranIn,
  line,
  onLine,
  wrap,
  onWrap,
  onClose,
}: {
  /** the output it is of: in the pipeline the step ran in */
  o: OutputRef;
  path: string;
  /** the last attempt of the step */
  attempts: number;
  /** the pipeline the step ran in, if it was not run again in this one */
  ranIn?: number;
  /** the line it is opened at and that is marked, from the end if negative */
  line?: number;
  onLine: (n: number | undefined) => void;
  /** long lines go on in the next row */
  wrap: boolean;
  onWrap: (on: boolean) => void;
  onClose: () => void;
}) {
  const [at, setAt] = useState<Turn>(() => ({ ...(line ? { around: line } : START), turn: 0 }));
  /** the last search, which is there to go back to */
  const [found, setFound] = useState<Turn<{ find: LogQuery }>>();
  const [text, setText] = useState('');
  const [regex, setRegex] = useState(false);
  const [details, setDetails] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  const phone = useLayout() === 'phone';
  useShortcuts({ '/': () => field.current?.focus() });

  const find = 'find' in at ? at.find : undefined;
  // what was searched is marked in the file, too
  const marks = found?.find;
  const match = useMemo(() => matcher(marks), [marks]);
  const tellTop = useRef<(n: number | undefined) => void>(undefined);
  const read = useInfiniteQuery({
    queryKey: ['outputText', o.step_id, o.attempt, o.name, path, at],
    queryFn: ({ pageParam, signal }) => readText(o, path, at, pageParam, signal),
    initialPageParam: firstAsk(at),
    getNextPageParam: (last) => askAfter(last, at),
    getPreviousPageParam: (first) => askBefore(first, at),
    maxPages: find ? undefined : WINDOWS,
    staleTime: Infinity,
    // what was found is there to go back to
    gcTime: find ? 60_000 : 0,
    retry: again,
  });
  const windows = read.data?.pages;
  const { lines, count } = useMemo(() => {
    const { lines, count } = linesOf(windows ?? []);
    return { lines: withDiffs(lines).lines, count };
  }, [windows]);
  const first = windows?.[0];
  const last = windows?.at(-1);
  const told = line && numberOf(line, count);
  // a line there is not may be asked for by an address
  const marked = told && told <= (count ?? told) ? told : undefined;

  const turn = useRef(0);
  const goTo = useCallback((to: Place) => setAt({ ...to, turn: ++turn.current }), []);
  const go = (to: Place) => {
    goTo(to);
    if (line) onLine(undefined);
  };
  const past = 'around' in at && first?.eof && !first.lines.length && first.line_count !== 0;
  useEffect(() => {
    if (past) go(END);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [past]);
  const leave = () => {
    setFound(undefined);
    if (find) goTo(START);
  };
  const search = () => {
    const t = text.trim();
    if (!t) return leave();
    const query: LogQuery = { kind: regex ? 'regex' : 'text', text: regex ? text : t };
    const to = { find: query, turn: ++turn.current };
    setFound(to);
    setAt(to);
    if (line) onLine(undefined);
  };
  const pick = useCallback(
    (n: number) => {
      // out of what was found to its place in the file
      if (find) goTo({ around: n });
      onLine(n === marked && !find ? undefined : n);
    },
    [find, marked, onLine, goTo],
  );

  const end = last && !read.hasNextPage ? endOf(last, at) : undefined;
  const note = windows ? foundText(windows) : read.isError ? '' : 'searching…';
  const failed = (retry: () => Promise<unknown>, place?: string) => (
    <p role={place ? undefined : 'alert'} className={place}>
      {read.error?.message}{' '}
      <button type="button" className="btn sm" onClick={() => void retry()}>
        Try again
      </button>
    </p>
  );
  const isAt = (to: { from: number }) => 'from' in at && at.from === to.from;
  const label = marked && (marked > 0 ? `line ${num(marked)}` : `line ${num(-marked)} from the end`);
  return (
    <section className="txf" aria-label={'File ' + path} data-testid="text-file">
      <div className="txf-h">
        <button type="button" className="btn sm icon quiet" aria-label="Back to the files" onClick={onClose}>
          <span className="txf-back">
            <Icon name="chev-r" size={16} />
          </span>
        </button>
        <div className="txf-n">
          <span className="mono i2">{o.name}</span>
          <span className="i3 sep"> › </span>
          <span className="p mono">
            <Path>{path}</Path>
          </span>
          <span className="sz">
            {first && ` · ${bytes(first.size)}`}
            {first?.gzip && ', unpacked'}
            {o.attempt < attempts && ` · attempt ${o.attempt} of ${attempts}`}
          </span>
          {/* by itself, so that a phone puts it in the next row if need be */}
          {ranIn && <span className="sz">{` · from #${ranIn}`}</span>}
        </div>
        <button
          type="button"
          className={'btn sm quiet' + (details ? ' on' : '')}
          aria-expanded={details}
          onClick={() => setDetails(!details)}
        >
          Details
        </button>
        <Download o={o} path={path} icon />
      </div>
      {details && <FileDetails o={o} path={path} />}
      {first?.kind === 'binary' ? (
        <div className="txf-no">
          <p>
            {first.gzip ? 'What is in this gzip is not a text.' : 'This file is not a text.'} Download it to open it.
          </p>
          <Download o={o} path={path} />
        </div>
      ) : (
        <>
          <div className="txf-b">
            <div className="seg" role="group" aria-label="Read from">
              {found && (
                <button
                  type="button"
                  className={at === found ? 'on' : undefined}
                  aria-pressed={at === found}
                  title="The lines that match"
                  onClick={() => setAt(found)}
                >
                  Found
                </button>
              )}
              {(
                [
                  ['Start', START],
                  ['End', END],
                ] as const
              ).map(([name, to]) => (
                <button
                  key={name}
                  type="button"
                  className={isAt(to) ? 'on' : undefined}
                  aria-pressed={isAt(to)}
                  onClick={() => go(to)}
                >
                  {name}
                </button>
              ))}
            </div>
            <form
              className={'grep' + (find && read.isError ? ' bad' : '')}
              role="search"
              onSubmit={(e) => {
                e.preventDefault();
                search();
              }}
            >
              <Icon name="search" size={14} />
              <input
                ref={field}
                placeholder={regex ? 'regex (RE2)' : 'Find lines'}
                value={text}
                onChange={(e) => setText(e.target.value)}
                enterKeyHint="search"
                aria-label="Find lines in the file"
                spellCheck={false}
              />
              <button
                type="button"
                className={'rx' + (regex ? ' on' : '')}
                aria-pressed={regex}
                title={regex ? 'Regular expression (RE2): on' : 'Regular expression (RE2): off'}
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => setRegex(!regex)}
              >
                .*
              </button>
              {(text || find) && (
                <button
                  type="button"
                  className="x"
                  aria-label="Clear the search"
                  onClick={() => {
                    setText('');
                    leave();
                  }}
                >
                  <Icon name="x" size={14} />
                </button>
              )}
            </form>
            <button
              type="button"
              className={'btn sm icon quiet' + (wrap ? ' on' : '')}
              aria-label="Wrap long lines"
              title="Wrap long lines"
              aria-pressed={wrap}
              onClick={() => onWrap(!wrap)}
            >
              <Icon name="wrap" size={16} />
            </button>
            {find ? (
              <span className="info" role="status">
                {note}
              </span>
            ) : (
              <Top tell={tellTop} count={count} short={phone} />
            )}
            {label && !find && (
              <span className="at">
                <Copy text={location.href} label={'Copy link to ' + label} icon={phone} />
              </span>
            )}
          </div>
          <Rows
            // another place is another list: it does not stay where the last one was
            key={JSON.stringify(at)}
            at={at}
            lines={lines}
            count={count}
            marked={marked}
            match={match}
            wrap={wrap}
            onLine={pick}
            tellTop={tellTop}
            onStart={
              read.hasPreviousPage && !read.isFetching && !read.isError
                ? () => void read.fetchPreviousPage()
                : undefined
            }
            before={
              read.isFetchPreviousPageError
                ? failed(() => read.fetchPreviousPage())
                : // the lines before wait for it, too
                  read.isFetchNextPageError && read.hasPreviousPage && failed(() => read.fetchNextPage(), 'at-start')
            }
            onEnd={read.hasNextPage && !read.isFetching && !read.isError ? () => void read.fetchNextPage() : undefined}
          >
            {read.isError && !read.isFetchPreviousPageError ? (
              failed(() => (windows ? read.fetchNextPage() : read.refetch()))
            ) : read.isFetching ? (
              <p>{find ? 'Searching…' : 'Reading the file…'}</p>
            ) : (
              end !== undefined && <p>{count === 0 ? 'The file is empty.' : end}</p>
            )}
          </Rows>
        </>
      )}
    </section>
  );
}

/** Where one is in the file: its first line in view. By itself, as it changes with each line that is scrolled. */
function Top({
  tell,
  count,
  short,
}: {
  tell: RefObject<((n: number | undefined) => void) | undefined>;
  count?: number;
  short: boolean;
}) {
  const [n, setN] = useState<number>();
  useLayoutEffect(() => {
    tell.current = setN;
    return () => void (tell.current = undefined);
  }, [tell]);
  if (!n) return <span className="info" />;
  const of = count === undefined ? '' : ` of ${num(count)}`;
  return (
    <span className="info top" title="The first line in view" data-testid="top-line">
      {n < 0 ? `line ${num(-n)} from the end` : (short && of ? '' : 'line ') + num(n) + of}
    </span>
  );
}

/** The lines, in a list that scrolls as any other. What is in view stays there as others come before it. */
function Rows({
  at,
  lines,
  count,
  marked,
  match,
  wrap,
  onLine,
  tellTop,
  onStart,
  onEnd,
  before,
  children,
}: {
  at: Place;
  lines: TextLine[];
  count?: number;
  marked?: number;
  match?: Matcher;
  wrap: boolean;
  onLine: (n: number) => void;
  /** is told the first line in view, or that there is none */
  tellTop: RefObject<((n: number | undefined) => void) | undefined>;
  /** reads the lines before, or after; undefined if there are none, or some are read now */
  onStart?: () => void;
  onEnd?: () => void;
  /** over the first line in view, or if it is at-start over the first there is */
  before: ReactNode;
  /** after the last line */
  children: ReactNode;
}) {
  const box = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLOListElement>(null);
  const top = useRef<HTMLDivElement>(null);
  const bottom = useRef<HTMLDivElement>(null);
  /** the first line in view, and how far over the edge it begins */
  const kept = useRef<{ n: number; over: number } | undefined>(undefined);
  const placed = useRef(false);

  const keep = () => {
    const rows = list.current!.children as HTMLCollectionOf<HTMLElement>;
    const y = box.current!.scrollTop;
    let [lo, hi] = [0, rows.length - 1];
    while (lo < hi) {
      const mid = (lo + hi) >> 1;
      if (rows[mid]!.offsetTop + rows[mid]!.offsetHeight > y) hi = mid;
      else lo = mid + 1;
    }
    const row = rows[lo];
    kept.current = row && { n: Number(row.dataset.n), over: y - row.offsetTop };
    tellTop.current?.(kept.current?.n);
  };
  useLayoutEffect(() => {
    if (!lines.length) return;
    const el = box.current!;
    const row = (n: number) => list.current!.querySelector<HTMLElement>(`[data-n="${numberOf(n, count)}"]`);
    if (!placed.current) {
      placed.current = true;
      if ('around' in at) {
        // of a line after the end, the last
        const to = row(at.around) ?? (list.current!.lastElementChild as HTMLElement);
        el.scrollTop = to.offsetTop - el.clientHeight * 0.4;
        // what was found in the line may be past the edge
        const over = to.querySelector('mark')?.getBoundingClientRect().right ?? 0;
        el.scrollLeft = Math.max(0, over + 40 - el.getBoundingClientRect().right);
      } else if ('find' in at) {
        // back at what was found: the line one went to
        const to = marked && row(marked);
        if (to) el.scrollTop = to.offsetTop - el.clientHeight * 0.4;
      } else if ('from' in at && at.from < 0) el.scrollTop = el.scrollHeight;
    } else if (kept.current) {
      const to = row(kept.current.n);
      if (to) el.scrollTop = to.offsetTop + kept.current.over;
    }
    keep();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [at, lines, count, wrap]);

  // one of the ends is near: made anew after each window, as it may be near still
  useEffect(() => {
    if (!placed.current && lines.length) return;
    const ends = new IntersectionObserver(
      (seen) => {
        for (const e of seen) if (e.isIntersecting) (e.target === top.current ? onStart : onEnd)?.();
      },
      { root: box.current, rootMargin: '800px 0px' },
    );
    if (onStart && lines.length) ends.observe(top.current!);
    if (onEnd) ends.observe(bottom.current!);
    return () => ends.disconnect();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [lines, !onStart, !onEnd]);

  // no room for the numbers there: a tap on a line picks it, as in the log
  const phone = useLayout() === 'phone';
  const widest = Math.max(...[lines[0], lines.at(-1)].map((l) => String(l?.n ?? '').length));
  return (
    <div
      className={'txf-l' + (wrap ? ' wrap' : '') + ('find' in at ? ' found' : '')}
      ref={box}
      tabIndex={0}
      role="region"
      aria-label="Lines"
      style={{ '--g': `${widest + 3}ch` } as CSSProperties}
      onScroll={keep}
      data-testid="text-lines"
    >
      <div className="txf-beg">{before}</div>
      <div ref={top} />
      <ol ref={list}>
        {lines.map((l, i) => (
          <Row
            key={l.n}
            line={l}
            // lines of a search that do not follow each other
            gap={i > 0 && l.n !== lines[i - 1]!.n + 1}
            marked={l.n === marked}
            match={match}
            tap={phone}
            numbered={phone && ('find' in at || l.n === marked)}
            onLine={onLine}
          />
        ))}
      </ol>
      <div className="txf-end" ref={bottom} role="status">
        {children}
      </div>
    </div>
  );
}

const Row = memo(function Row({
  line,
  gap,
  marked,
  match,
  tap,
  numbered,
  onLine,
}: {
  line: TextLine;
  gap: boolean;
  marked: boolean;
  match?: Matcher;
  tap: boolean;
  /** it tells its number itself */
  numbered: boolean;
  onLine: (n: number) => void;
}) {
  return (
    <li
      className={'ln' + (marked ? ' sel sel-a sel-z' : '') + (gap ? ' gap' : '')}
      data-n={line.n}
      // but not the end of selecting text
      onClick={tap ? () => getSelection()?.isCollapsed !== false && onLine(line.n) : undefined}
    >
      {!tap && (
        <button
          type="button"
          className="n"
          title={line.n < 0 ? 'Counted from the end. Select this line' : 'Select this line'}
          onClick={() => onLine(line.n)}
        >
          {line.n}
        </button>
      )}
      <span className="x">
        {numbered && <span className="no">{line.n}</span>}
        {paint(line, match)}
        {line.cut && <span className="i3"> the line goes on, cut here</span>}
      </span>
    </li>
  );
});
