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

// The panel of an open step: its header and tabs (Log, Tests, Files, Details). The Log tab
// has the cause banner, the search (text or regex, next and previous match),
// the Errors filter, line selection with copying, and following the tail of a
// running step's log.
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ComponentProps,
  type RefObject,
} from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { HttpError, keys, q } from '../../lib/api/client';
import { groupsOf, isFinal, logQ, readLog } from '../../lib/api/logs';
import type { Cause, PipelineSummary, Step } from '../../lib/api/types';
import { stepKind, stepSeconds, waitsWhy, type AttentionGroup } from '../../lib/model/pipeline';
import { human, num, spanSeconds, statusWord } from '../../lib/model/words';
import { afterOf, BESIDE } from '../../lib/model/after';
import { removedBefore, removedLog } from '../../lib/model/removedLog';
import { kindOf, TERMINAL, type Kind } from '../../lib/model/kind';
import { formatLines, parseLines, type LineRange } from '../../lib/model/pipelineSearch';
import {
  findMatch,
  foundLines,
  matcher,
  withCount,
  type FoundLines,
  type Note,
  type LogQuery,
} from '../../lib/model/logSearch';
import { logCurl, logUrl } from '../../lib/model/menu';
import { useCopy } from '../../lib/clipboard';
import { useShortcuts } from '../../lib/hooks';
import { useKeyboard } from '../../lib/keyboard';
import { useLayout } from '../../lib/layout';
import { load, save, useFolding } from '../../lib/prefs';
import { BackButton } from '../Back';
import { Glyph, Icon } from '../glyphs';
import { Tabs } from '../Tabs';
import { FoldItems } from './FoldItems';
import { LogView, pageOf, type LogHandle } from './LogView';
import { TestsLabel, TestsTab, useStepTests } from './TestsTab';
import { CrashFiles, FilesLabel } from './CrashFiles';
import { FilesTab } from './filesLazy';
import { DeleteLog } from './deleteLogLazy';
import { CopyItem, Line as Between, Menu } from './Menu';
import { RanIn } from './restartChoice';
import { useBrief } from './useBrief';
import { fileParam, type PipelineOutputs } from '../../lib/model/outputs';
import './StepPanel.css';

const TABS = ['Log', 'Tests', 'Files', 'Details'] as const;
type Tab = (typeof TABS)[number];
/** Lines "Copy lines" copies at most. */
export const MAX_COPY_LINES = 5000;
/** How long a log waits for its groups, which come with its size, and for what its card of the cause tells. */
const LOG_WAIT_MS = 300;

const lineOf = (n: number): LineRange => ({ from: n, to: n });

export function StepPanel({
  p,
  step,
  cause,
  causes,
  groups,
  sameIn,
  lines,
  file,
  initialTab,
  files,
  onClose,
  wide,
  onWide,
  onTree,
  now,
}: {
  p: PipelineSummary;
  step: Step;
  cause?: Cause;
  causes: Map<number, Cause>;
  groups: AttentionGroup[];
  sameIn: Step[];
  /** the URL's L: a line or a range */
  lines?: string;
  /** and its file: L is a line of that then */
  file?: string;
  /** the tab to open at: Tests, from the pipeline's tests entry, or Files */
  initialTab?: Tab;
  /** what the steps left, once it is read */
  files: { outputs?: PipelineOutputs; error: boolean };
  onClose: () => void;
  /** the log alone, without the tree; in a narrow window without the tabs and the cause */
  wide: boolean;
  onWide: () => void;
  /** a narrow window: shows the tree, which is not beside the step there */
  onTree?: () => void;
  now: number;
}) {
  const [asked, setTab] = useState<Tab>(initialTab ?? 'Log');
  const kind = stepKind(step);
  const running = !TERMINAL.has(kind);
  const qc = useQueryClient();
  // once the step ends, what was read of its log while it ran is read again
  const wasRunning = useRef(running);
  useEffect(() => {
    if (wasRunning.current && !running) {
      void qc.invalidateQueries({ queryKey: keys.logMeta(step.id) });
      void qc.invalidateQueries({ queryKey: keys.log(step.id) });
    }
    wasRunning.current = running;
  }, [qc, running, step.id]);

  // else the tree closes it (Navigator)
  useShortcuts({ z: onWide, ...(wide || onTree ? { Escape: onClose } : {}) });
  const phone = useLayout() === 'phone';
  const [wrap, setWrap] = useWrap(phone);
  const viewRef = useRef<LogHandle>(null);
  /** the step whose log is asked to be deleted */
  const [deleting, setDeleting] = useState<number>();
  const ref = useRef<HTMLElement>(null);
  useKeyboard(ref, !!onTree);

  // the tests of a step that ended: the tab shows only when its log told some, or is being read
  const tests = useStepTests(step, kind, 'problems', now);
  const hasTests = tests.state === 'read' || tests.state === 'reading';
  const outputs = files.outputs?.steps.get(step.id);
  const hasFiles = !!outputs;
  // the step has no such tab, once that is known: its log
  const none =
    asked === 'Tests'
      ? !hasTests && tests.state !== 'running' && (tests.q.isSuccess || step.there === false)
      : asked === 'Files' && !hasFiles && (!!files.outputs || files.error);
  const tab = none ? 'Log' : asked;
  // the URL asked for another tab of the step that is open
  useEffect(() => {
    if (initialTab) setTab(initialTab);
  }, [initialTab]);
  const navigate = useNavigate({ from: '/r/$owner/$repo/p/$number' });
  // a test's line opens the Log tab there
  const openLine = (n: number) => {
    setTab('Log');
    void navigate({ search: (s) => ({ ...s, tab: undefined, file: undefined, L: String(n) }), state: true });
  };

  const onFileLine = useCallback(
    (n: number | undefined) =>
      void navigate({ search: (s) => ({ ...s, L: n ? String(n) : undefined }), replace: true, state: true }),
    [navigate],
  );

  // the last lines of the log tell what became of the outputs
  const openEnd = () =>
    void qc.fetchQuery(logQ.meta(step.id)).then(
      (m) => (m.line_count ? openLine(m.line_count) : setTab('Log')),
      () => setTab('Log'),
    );

  const secs = stepSeconds(step, now);
  const after = afterOf(step);
  const widen = onTree
    ? wide
      ? 'Show the tabs and the cause'
      : 'Show the log alone'
    : wide
      ? 'Show the steps'
      : 'Widen the log';
  // within a button there is only text
  const Line = onTree ? 'span' : 'div';
  const title = (
    <>
      <Line className="a">
        <span>{step.workflow} ›</span> {step.name}
      </Line>
      <Line className={'s' + (after ? ' parts' : '')}>
        {after ? (
          <>
            <b className={'st-' + after.kind}>{after.commands}</b> · <code>after:</code>
            {'\u00a0' + after.after}
          </>
        ) : (
          <b className={'st-' + kind}>{statusWord(step.status, kind)}</b>
        )}
        {step.ran_in && ` in #${step.ran_in}`}
        {!after && step.exit_code !== undefined && ` · exit\u00a0${step.exit_code}`}
        {secs !== undefined && ` · ${running ? clockOf(secs) : human(secs).replaceAll(' ', '\u00a0')}`}
        {step.attempts && step.attempts > 1 ? ` · ${step.attempts} tries` : ''}
      </Line>
    </>
  );
  return (
    <section
      className={'panel' + (onTree && wide && tab === 'Log' ? ' alone' : '')}
      aria-label={'Step ' + step.name}
      ref={ref}
    >
      <div className="ph">
        {phone && <BackButton label="Back to the pipeline" onClick={onClose} />}
        <Glyph kind={step.ran_in ? 'credit' : after?.runs ? after.kind : kind} size={18} />
        {onTree ? (
          // the header of the page is not there on a phone
          <h1>
            <button type="button" className="ti" aria-haspopup="dialog" title="Choose a step" onClick={onTree}>
              {title}
            </button>
          </h1>
        ) : (
          <div className="ti">{title}</div>
        )}
        {onTree && !phone && tab === 'Log' && (
          <button
            type="button"
            className={'btn icon quiet' + (wrap ? ' on' : '')}
            aria-label="Wrap long lines"
            aria-pressed={wrap}
            onClick={() => setWrap(!wrap)}
            data-testid="wrap"
          >
            <Icon name="wrap" size={18} />
          </button>
        )}
        {(!onTree || tab === 'Log') && (
          <button
            className={'btn sm icon quiet' + (wide ? ' on' : '')}
            aria-label={widen}
            aria-pressed={wide}
            title={widen + ' (z)'}
            onClick={onWide}
          >
            <Icon name="expand" size={15} />
          </button>
        )}
        <StepMenu
          p={p}
          step={step}
          running={running}
          wrap={phone && tab === 'Log' ? [wrap, setWrap] : undefined}
          view={viewRef}
          onDelete={() => setDeleting(step.id)}
        />
        {!phone && (
          <button className="btn sm quiet" title="Close" aria-label={onTree && 'Close'} onClick={onClose}>
            <Icon name="x" size={15} />
            <kbd>Esc</kbd>
          </button>
        )}
      </div>
      <Tabs
        label="Of the step"
        value={tab}
        onPick={setTab}
        tabs={TABS.filter((t) => (t !== 'Tests' || hasTests) && (t !== 'Files' || hasFiles)).map((t) => [
          t,
          <>
            {t}
            {t === 'Tests' && <TestsLabel page={tests.q.data} reading={tests.state === 'reading'} />}
            {t === 'Files' && outputs && <FilesLabel outputs={outputs.now} step={step} now={now} />}
            {t === 'Files' && step.ran_in && <span className="of-n">from #{step.ran_in}</span>}
          </>,
        ])}
      />
      {deleting === step.id && !running && (
        <DeleteLog step={step} number={p.number} onClose={() => setDeleting(undefined)} />
      )}
      {step.ran_in && <RanIn p={p} step={step} now={now} />}
      {tab === 'Details' ? (
        <Details step={step} kind={kind} cause={cause} now={now} />
      ) : tab === 'Tests' ? (
        <TestsTab step={step} kind={kind} now={now} onLine={openLine} />
      ) : tab === 'Files' ? (
        outputs && (
          <FilesTab
            outputs={outputs}
            step={step}
            now={now}
            onLog={openEnd}
            file={file}
            line={file && lines}
            onFile={(o, path) =>
              void navigate({
                search: (s) => ({ ...s, tab: 'files', file: o && fileParam(o, path!), L: undefined }),
                replace: !o,
                state: true,
              })
            }
            onLine={onFileLine}
            wrap={wrap}
            onWrap={setWrap}
          />
        )
      ) : (
        <LogTab
          viewRef={viewRef}
          p={p}
          step={step}
          kind={kind}
          running={running}
          cause={cause}
          causes={causes}
          groups={groups}
          sameIn={sameIn}
          lines={file ? undefined : lines}
          outputs={files.outputs}
          outputsIn={!!files.outputs || files.error}
          onFiles={() => setTab('Files')}
          now={now}
          wrap={!!onTree && wrap}
          narrow={!!onTree}
          onTree={phone ? onTree : undefined}
        />
      )}
    </section>
  );
}

/** What can be done with a log; none for a step that has none. On a phone it has the wrapping of the lines too. */
function StepMenu({
  p,
  step,
  running,
  wrap,
  view,
  onDelete,
}: {
  p: PipelineSummary;
  step: Step;
  running: boolean;
  wrap?: ReturnType<typeof useWrap>;
  /** the log on screen, if it is */
  view: RefObject<LogHandle | null>;
  onDelete: () => void;
}) {
  const by = useCopy();
  const there = step.there !== false && !!step.started_at;
  const { data: log, error } = useQuery({ ...logQ.meta(step.id, running), enabled: there, refetchInterval: false });
  const none = removedLog(log) || (log?.line_count === 0 && !running) || (error as HttpError | null)?.status === 404;
  if (!there || none) return null;
  // the file is named after the run the step ran in
  const curl = logCurl({ repo: p.repo, number: step.ran_in ?? p.number }, step, location.origin);
  return (
    <Menu name="Step menu" testid="step-menu" small>
      {(close) => (
        <>
          {wrap && (
            <button
              type="button"
              role="menuitemcheckbox"
              className="pop-i"
              aria-checked={wrap[0]}
              onClick={() => wrap[1](!wrap[0])}
              data-testid="wrap"
            >
              <span className="pop-t">Wrap long lines</span>
              {wrap[0] && <Icon name="check" size={14} />}
            </button>
          )}
          <FoldItems view={view} close={close} />
          {(wrap || view.current?.foldAll) && <Between />}
          <a role="menuitem" className="pop-i" href={logUrl(step.id)} data-testid="log-download">
            <span className="pop-t">Download log</span>
            <Icon name="down" size={14} />
          </a>
          <CopyItem by={by} id="curl" text={curl} label="Copy the download command" icon="copy" />
          {/* of one taken over it is on the page of the run it is of */}
          {p.rights.admin && !running && !step.ran_in && (
            <>
              <Between />
              <button
                type="button"
                role="menuitem"
                className="pop-i del"
                onClick={() => {
                  close();
                  onDelete();
                }}
              >
                <span className="pop-t">Delete the log…</span>
              </button>
            </>
          )}
        </>
      )}
    </Menu>
  );
}

/** Kept for the tab too, which may have no storage. */
let wrapChosen = load('stratim.wrap');

/** Whether long lines go on in the next row: on a phone they do until told otherwise. The choice is kept. */
function useWrap(phone: boolean): [boolean, (on: boolean) => void] {
  const [chosen, setChosen] = useState(wrapChosen);
  return [
    chosen ? chosen === 'on' : phone,
    (on) => {
      wrapChosen = on ? 'on' : 'off';
      setChosen(wrapChosen);
      save('stratim.wrap', wrapChosen);
    },
  ];
}

/** 4:12 of a running step */
function clockOf(s: number): string {
  const m = Math.floor(s / 60);
  return m >= 60
    ? `${Math.floor(m / 60)}:${String(m % 60).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`
    : `${m}:${String(s % 60).padStart(2, '0')}`;
}

function LogTab({
  viewRef,
  p,
  step,
  kind,
  running,
  cause,
  causes,
  groups,
  sameIn,
  lines,
  outputs,
  outputsIn,
  onFiles,
  now,
  wrap,
  narrow,
  onTree,
}: {
  viewRef: RefObject<LogHandle | null>;
  p: PipelineSummary;
  step: Step;
  kind: Kind;
  running: boolean;
  cause?: Cause;
  causes: Map<number, Cause>;
  groups: AttentionGroup[];
  sameIn: Step[];
  lines?: string;
  outputs?: PipelineOutputs;
  /** they are read, or cannot be */
  outputsIn: boolean;
  onFiles: () => void;
  now: number;
  wrap: boolean;
  /** of a finger, which has no Shift */
  narrow: boolean;
  /** a phone: the tools are in a bar below, with a button for the tree */
  onTree?: () => void;
}) {
  const phone = !!onTree;
  const failed = kind === 'fail';
  const qc = useQueryClient();
  const range = useMemo(() => parseLines(lines), [lines]);
  // the page of the line to open at is asked at once, with the meta, not
  // after it: opening at the cause is one round trip
  useState(() => {
    const at = range?.from ?? cause?.line;
    if (at) void qc.prefetchQuery(logQ.page(step.id, pageOf(at)));
  });
  // explain gives the line count and every cause (minimap ticks); a step that
  // did not fail is asked its log meta instead
  const gone = step.there === false; // with its run: nothing is asked for
  const explain = useQuery({ ...q.explain(step.id), enabled: failed && !gone });
  const meta = useQuery({ ...logQ.meta(step.id, running), enabled: !gone });
  const why = waitsWhy(p.workflows.find((w) => w.steps.some((s) => s.id === step.id)));
  const lineCount = meta.data?.line_count ?? (explain.data?.line_count || undefined);
  const removed = step.ran_in ? removedBefore(step, meta.data) : removedLog(meta.data, statusWord(step.status, kind));
  const after = afterOf(step);
  const causeLine = cause?.line ?? explain.data?.causes[0]?.line;
  const ticks = useMemo(
    () => explain.data?.causes.map((c) => c.line).filter((n): n is number => !!n) ?? [],
    [explain.data],
  );
  const others = sameIn.filter((s) => s.id !== step.id);

  const grepRef = useRef<HTMLInputElement>(null);
  const [text, setText] = useState('');
  const [regex, setRegex] = useState(false);
  const [active, setActive] = useState<LogQuery | undefined>();
  /** on a phone the field is a button until it is used, and then has the bar */
  const [finding, setFinding] = useState(false);
  /** and the errors have it while they are gone through; the same button ends it */
  const stepping = phone && !finding && active?.kind === 'errors';
  const [note, setNote] = useState<Note | undefined>();
  const [follow, setFollow] = useState(() => running && !range && !causeLine);
  const navigate = useNavigate({ from: '/r/$owner/$repo/p/$number' });
  const setL = (r: LineRange | undefined) =>
    void navigate({
      search: (s) => ({ ...s, tab: undefined, file: undefined, L: r && formatLines(r) }),
      replace: true,
      state: true,
    });
  /** what a range begins with: a line, or a folded group */
  const anchor = useRef<LineRange | undefined>(range && lineOf(range.from));
  const { copy, state } = useCopy();
  const match = useMemo(() => matcher(active), [active]);

  // the log is drawn folded if its groups come in time, and else as it is
  const groupsIn = groupsOf(meta.data);
  const [late, setLate] = useState(false);
  useEffect(() => {
    const t = setTimeout(() => setLate(true), LOG_WAIT_MS);
    return () => clearTimeout(t);
  }, []);
  // what is kept from another visit, while the step ran, may lack the last of them
  const known = !!groupsIn && !meta.data?.groups_asks && (isFinal(meta.data) || meta.isFetchedAfterMount);
  // and under its card of the cause, which grows with the cause and the cores
  const told = !failed || gone || ((!!cause || !explain.isPending) && outputsIn);
  const settled = useRef(false);
  settled.current ||= (known && told) || late || meta.isError;
  const cardRef = useRef<HTMLDivElement>(null);
  const card = useRef({ width: 0, height: 0, view: viewRef.current });
  useLayoutEffect(() => {
    const { offsetWidth: width = 0, offsetHeight: height = 0 } = cardRef.current ?? {};
    const by = height - card.current.height;
    // not of a log that is drawn with it
    if (by && width === card.current.width && card.current.view) viewRef.current?.grown(by);
    card.current = { width, height, view: viewRef.current };
  });
  // a window that changes its width draws none of this again
  useEffect(() => {
    const el = cardRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => {
      const { offsetWidth: width, offsetHeight: height } = el;
      if (width !== card.current.width) card.current = { ...card.current, width, height };
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, [failed]);
  const folding = useFolding();
  const foundKey = [...keys.log(step.id), 'found', active];
  const found = useQuery({
    queryKey: foundKey,
    queryFn: ({ signal }) =>
      foundLines(readLog, step.id, active!, lineCount ?? 0, qc.getQueryData<FoundLines>(foundKey), signal),
    // after the search, which it would hold up
    enabled: !!active && !!meta.data && !!(note?.at || note?.way),
    staleTime: Infinity,
    retry: false,
  });
  // the log grew: the search goes on in what is new
  const { data: foundNow, refetch: findOn } = found;
  useEffect(() => {
    if (foundNow && !foundNow.to && foundNow.of < (lineCount ?? 0)) void findOn({ cancelRefetch: false });
  }, [foundNow, lineCount, findOn]);
  const exit = step.after?.exit_code;
  const afterFor = spanSeconds(step.after?.started_at, step.after?.finished_at, now);

  useEffect(() => {
    if (!running) setFollow(false);
  }, [running]);
  useShortcuts({
    '/': () => grepRef.current?.focus(),
  });

  // one search at a time: a new one, another query or mode, or leaving the step cancels the last
  const search = useRef<AbortController | null>(null);
  const lastHit = useRef<number | undefined>(undefined);
  useEffect(() => () => search.current?.abort(), []);
  const step_ = async (query: LogQuery, dir: 1 | -1) => {
    search.current?.abort();
    const ctl = new AbortController();
    search.current = ctl;
    setActive(query);
    setNote({ text: 'searching…' });
    const at = lastHit.current ?? viewRef.current?.searchFrom(dir) ?? 0;
    try {
      const found = await findMatch(readLog, step.id, query, at, dir, ctl.signal);
      if (ctl.signal.aborted) return;
      const n = found.line;
      if (n === undefined) {
        const way = dir === 1 ? 'below' : 'above';
        setNote(
          found.gaveUp ? { text: `no match nearby ${way}: search again to go on` } : { text: `no match ${way}`, way },
        );
        // a search again goes on from where this one stopped
        if (found.gaveUp) lastHit.current = found.reached;
        return;
      }
      lastHit.current = n;
      setFollow(false);
      viewRef.current?.goTo(n);
      anchor.current = lineOf(n);
      setL({ from: n, to: n });
      setNote({ text: `${query.kind === 'errors' ? 'error-like line' : 'match'} at line ${num(n)}`, at: n });
    } catch (e) {
      if (ctl.signal.aborted) return;
      // a regex the server cannot read: its 400 says why
      const msg = e instanceof HttpError && e.status === 400 ? e.message : 'search failed: ' + String(e);
      setNote({ text: msg, bad: true });
    }
  };
  const queryOf = (): LogQuery | undefined => {
    const t = text.trim();
    if (!t) return undefined;
    return regex ? { kind: 'regex', text: t } : { kind: 'text', text: t };
  };
  const findIn = (dir: 1 | -1) => {
    const query = active?.kind === 'errors' && !text.trim() ? active : queryOf();
    if (query) void step_(query, dir);
  };
  // a new query or mode: the search under way is for the old one
  const resetSearch = () => {
    search.current?.abort();
    search.current = null;
    lastHit.current = undefined;
    setNote(undefined);
  };

  // without Shift: the button Extend, then the last line
  const [extending, setExtending] = useState(false);
  /** and shows the bar of the lines once one is tapped, not on opening at one */
  const [picked, setPicked] = useState(false);
  const onLine = (n: number, shift: boolean) => {
    const extend = shift || extending;
    setExtending(false);
    setPicked(true);
    lastHit.current = undefined;
    const from = extend ? anchor.current : undefined;
    const lines = viewRef.current!.spread({ from: Math.min(from?.from ?? n, n), to: Math.max(from?.to ?? n, n) });
    anchor.current = from ?? lines;
    setL(!extend && range && formatLines(range) === formatLines(lines) ? undefined : lines);
  };

  const copyLines = async (): Promise<string> => {
    if (!range) return '';
    const to = Math.min(range.to, range.from + MAX_COPY_LINES - 1);
    const out: string[] = [];
    for (let pg = pageOf(range.from); pg <= pageOf(to); pg++) {
      const w = await qc.fetchQuery(logQ.page(step.id, pg));
      for (const l of w.lines) if (l.n >= range.from && l.n <= to) out.push(l.text);
    }
    if (to < range.to)
      setNote({ text: `copied the first ${num(MAX_COPY_LINES)} lines of the ${num(range.to - range.from + 1)}` });
    return out.join('\n') + '\n';
  };

  const mode: 'all' | 'cause' | 'errors' =
    active?.kind === 'errors' ? 'errors' : causeLine && range?.from === causeLine && !active ? 'cause' : 'all';
  const mb = meta.data ? (meta.data.bytes / 1048576).toFixed(1) : '';
  const { brief, soon } = useBrief(p, groups, causes, failed);
  const briefState = state('brief');
  const linesState = state('lines');
  const linkState = state('link');

  return (
    <>
      {failed && (
        <div className="pc" ref={cardRef} data-testid="cause-banner">
          <Glyph kind="cause" size={16} />
          <div className="x">
            <div className="a">
              <b>First cause</b> ·{' '}
              {cause
                ? cause.title
                : removed && (gone || !explain.isPending)
                  ? 'not known'
                  : 'looking for it in the log…'}
            </div>
            <div className="s">
              <span>
                {cause && `${cause.kind} · confidence ${cause.confidence}`}
                {causeLine && lineCount ? ` · line ${num(causeLine)} of ${num(lineCount)}` : ''}
                {others.length > 0 && ` · same cause on ${others.map((s) => s.workflow).join(', ')}`}
              </span>
              <ToolButton
                icon="brief"
                state={briefState}
                label="Brief for an agent"
                small={narrow}
                size={15}
                {...soon}
                onClick={() => void copy('brief', brief)}
                data-testid="brief-step"
              />
            </div>
            <CrashFiles outputs={outputs} steps={[step]} now={now} onFiles={onFiles} />
          </div>
        </div>
      )}
      <div className={'tb' + (phone ? ' own-bar' : '') + (finding ? ' finding' : stepping ? ' stepping' : '')}>
        {onTree && (
          <button type="button" className="btn steps-b" aria-label="Steps" aria-haspopup="dialog" onClick={onTree}>
            <Icon name="pipes" />
            <span>Steps</span>
          </button>
        )}
        {!removed && (
          <label className={'grep' + (note?.bad ? ' bad' : '')}>
            <Icon name="search" size={14} />
            <input
              ref={grepRef}
              placeholder={regex ? 'regex (RE2)' : 'grep'}
              value={text}
              onChange={(e) => {
                setText(e.target.value);
                resetSearch();
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  findIn(e.shiftKey ? -1 : 1);
                }
              }}
              onFocus={() => setFinding(true)}
              onBlur={() => setFinding(!!text)}
              enterKeyHint="search"
              aria-label="Find in the log"
              aria-invalid={note?.bad || undefined}
              spellCheck={false}
              data-testid="grep"
            />
            <button
              type="button"
              className={'rx' + (regex ? ' on' : '')}
              aria-pressed={regex}
              title={regex ? 'Regular expression (RE2): on' : 'Regular expression (RE2): off'}
              // the field keeps the focus, and the keyboard
              onMouseDown={(e) => e.preventDefault()}
              onClick={() => {
                setRegex((r) => !r);
                resetSearch();
              }}
              data-testid="regex-toggle"
            >
              .*
            </button>
            <kbd>/</kbd>
            {phone && (
              <button
                type="button"
                className="x"
                aria-label="Close the search"
                onClick={() => {
                  setText('');
                  resetSearch();
                  setActive(undefined);
                  setFinding(false);
                  grepRef.current?.blur();
                }}
              >
                <Icon name="x" />
              </button>
            )}
          </label>
        )}
        {!removed && (!phone || finding || active) && (
          <div className="nav" role="group" aria-label="Matches">
            <button
              className="btn sm icon"
              aria-label="Previous match (Shift Enter)"
              title="Previous match (Shift Enter)"
              onClick={() => findIn(-1)}
            >
              <span className="up">
                <Icon name="chev-d" size={15} />
              </span>
            </button>
            <button
              className="btn sm icon"
              aria-label="Next match (Enter)"
              title="Next match (Enter)"
              onClick={() => findIn(1)}
              data-testid="next-match"
            >
              <Icon name="chev-d" size={15} />
            </button>
          </div>
        )}
        {!removed && (
          <div className="seg" role="group" aria-label="Lines">
            {!phone && (
              <button
                className={mode === 'all' ? 'on' : undefined}
                onClick={() => {
                  setActive(undefined);
                  resetSearch();
                }}
              >
                All
              </button>
            )}
            {(!phone || causeLine) && (
              <button
                className={mode === 'cause' ? 'on' : undefined}
                disabled={!causeLine}
                onClick={() => {
                  if (!causeLine) return;
                  setActive(undefined);
                  resetSearch();
                  setFollow(false);
                  viewRef.current?.goTo(causeLine);
                  anchor.current = lineOf(causeLine);
                  setL({ from: causeLine, to: causeLine });
                }}
              >
                {phone ? 'Cause' : 'Around cause'}
              </button>
            )}
            <button
              className={mode === 'errors' ? 'on' : undefined}
              title="Lines that look like errors: error, fatal, fail, panic, exception, assertion, abort, segfault. Enter or the arrows step through them."
              aria-pressed={phone ? mode === 'errors' : undefined}
              onClick={() => {
                if (stepping) {
                  setActive(undefined);
                  return resetSearch();
                }
                lastHit.current = mode === 'errors' ? lastHit.current : undefined;
                void step_({ kind: 'errors' }, 1);
              }}
              data-testid="errors"
            >
              Errors
            </button>
          </div>
        )}
        {running && (
          <button
            className={'btn sm mv follow' + (follow ? ' on' : '')}
            aria-pressed={follow}
            onClick={() => setFollow((f) => !f)}
            title="Keep the newest lines in view (End)"
            data-testid="follow"
          >
            <span className="up">
              <Icon name="push" size={14} />
            </span>
            {follow && !phone ? 'Following' : 'Follow'}
          </button>
        )}
        <span className={'info' + (note?.bad ? ' bad' : '')} role="status" data-testid="log-note">
          {removed?.short ??
            (note && withCount(note, found.data)) ??
            (why && !lineCount ? 'not started' : undefined) ??
            (lineCount !== undefined
              ? `${num(lineCount)} lines${mb ? ` · ${mb} MB` : ''}${running ? ' · streaming' : ''}`
              : meta.isError
                ? meta.error instanceof HttpError && meta.error.status === 404
                  ? 'no log'
                  : 'the log could not be read'
                : 'reading the log…')}
        </span>
      </div>
      {range && (!phone || picked) && (
        <div className="sel-bar" data-testid="selection">
          <span>
            {range.from === range.to ? (
              <>
                Line <b>{num(range.from)}</b>
              </>
            ) : (
              <>
                Lines <b>{num(range.from)}</b>–<b>{num(range.to)}</b> · {num(range.to - range.from + 1)} lines
              </>
            )}
            {!narrow && (
              <span className="i3">
                {' '}
                · Shift-click a line number to {range.from === range.to ? 'select a range' : 'change it'}
              </span>
            )}
          </span>
          {narrow && (
            <button
              type="button"
              className={'btn' + (extending ? ' on' : '')}
              aria-pressed={extending}
              onClick={() => {
                anchor.current ??= lineOf(range.from);
                setExtending(!extending);
              }}
            >
              {extending ? 'Tap the last line' : 'Extend'}
            </button>
          )}
          <ToolButton
            icon="copy"
            state={linesState}
            label="Copy lines"
            small={narrow}
            size={14}
            onClick={() => void copy('lines', copyLines)}
            data-testid="copy-lines"
          />
          <ToolButton
            icon="link"
            state={linkState}
            label="Copy link"
            small={narrow}
            size={14}
            onClick={() => void copy('link', location.href)}
            data-testid="copy-link"
          />
          <button
            className="btn sm icon quiet"
            aria-label="Clear the selection"
            onClick={() => {
              anchor.current = undefined;
              setExtending(false);
              setL(undefined);
            }}
          >
            <Icon name="x" size={14} />
          </button>
        </div>
      )}
      {removed ? (
        <div className="logw">
          <p className="log-none">
            <b>{removed.full}</b>
            <br />
            {removed.why}
          </p>
        </div>
      ) : lineCount && settled.current ? (
        <LogView
          groups={groupsIn}
          folding={folding}
          after={
            after?.from
              ? {
                  from: after.from,
                  exit: after.runs ? undefined : exit,
                  seconds: afterFor,
                  failed: kindOf(step.after!.status as Step['status']) === 'fail' || (!after.runs && !!exit),
                }
              : undefined
          }
          failed={step.after ? step.after.commands_status === 'failure' : failed}
          elapsed={running ? spanSeconds(step.started_at, undefined, now) : undefined}
          found={active && found.data}
          ref={viewRef}
          stepId={step.id}
          lineCount={lineCount}
          causeLine={causeLine}
          start={range?.from ?? causeLine ?? 1}
          selection={range}
          ticks={ticks}
          running={running}
          match={match}
          follow={follow}
          onFollow={setFollow}
          onLine={onLine}
          extending={extending}
          wrap={wrap}
          compact={phone}
        />
      ) : (
        <div className="logw">
          {why ? (
            <p className="log-none" data-testid="log-waits">
              <b>{why.title}</b>
              <br />
              {why.message}
            </p>
          ) : (
            (lineCount === 0 || meta.isError) && (
              <p className="log-none">
                {lineCount === undefined
                  ? 'There is no log to show.'
                  : running
                    ? 'No lines yet.'
                    : 'The step wrote no lines.'}
              </p>
            )
          )}
        </div>
      )}
    </>
  );
}

/** A button that copies: its words tell how it went; `small` has room for the sign alone. */
function ToolButton({
  icon,
  state,
  label,
  small,
  size,
  ...rest
}: {
  icon: 'brief' | 'copy' | 'link';
  state?: 'copied' | 'failed';
  label: string;
  small: boolean;
  size: number;
} & ComponentProps<'button'>) {
  const said = state === 'copied' ? 'Copied' : state === 'failed' ? 'Could not copy' : undefined;
  return (
    <>
      <button className={'btn sm' + (small ? ' icon' : '')} aria-label={small ? label : undefined} {...rest}>
        <Icon name={state === 'copied' ? 'check' : small && state ? 'x' : icon} size={small ? 17 : size} />
        {!small && (said ?? label)}
      </button>
      {small && (
        <span className="of-said" role="status">
          {said}
        </span>
      )}
    </>
  );
}

/** 2026-12-01 11:42:07, local time, without Intl. */
function at(iso: string | undefined): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const p2 = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p2(d.getMonth() + 1)}-${p2(d.getDate())} ${p2(d.getHours())}:${p2(d.getMinutes())}:${p2(d.getSeconds())}`;
}

/** What the API tells of the step: rows without data are left out. */
function Details({ step, kind, cause, now }: { step: Step; kind: Kind; cause?: Cause; now: number }) {
  const secs = stepSeconds(step, now);
  const rows: [string, React.ReactNode][] = [
    ['Step', <span className="mono">{step.name}</span>],
    ['Workflow', step.workflow],
    ['Status', statusWord(step.status, kind) + (step.ignored ? ' (its failure is ignored)' : '')],
  ];
  if (step.background) rows.push(['In the background', BESIDE]);
  if (step.exit_code !== undefined) rows.push(['Exit code', <span className="mono">{step.exit_code}</span>]);
  const after = afterOf(step);
  if (after)
    rows.push([
      'Parts',
      <>
        {after.commands} · <code>after:</code> {after.after}
      </>,
    ]);
  if (step.started_at) rows.push(['Started', at(step.started_at)]);
  if (step.finished_at) rows.push(['Finished', at(step.finished_at)]);
  if (secs !== undefined) rows.push([running(kind) ? 'Running for' : 'Duration', human(secs)]);
  if (step.attempts && step.attempts > 1) rows.push(['Tries', String(step.attempts)]);
  if (step.error) rows.push(['Error', step.error]);
  if (cause)
    rows.push([
      'Cause',
      <>
        <span className="mono">{cause.title}</span>
        <span className="i3">
          {' '}
          · {cause.kind} · confidence {cause.confidence}
          {cause.line ? ` · line ${num(cause.line)}` : ''}
        </span>
      </>,
    ]);
  rows.push(['Step id', <span className="mono">{step.id}</span>]);
  return (
    <dl className="step-details" tabIndex={0} data-testid="details">
      {rows.map(([k, v]) => (
        <div key={k}>
          <dt>{k}</dt>
          <dd>{v}</dd>
        </div>
      ))}
    </dl>
  );
}

const running = (k: Kind) => k === 'run';
