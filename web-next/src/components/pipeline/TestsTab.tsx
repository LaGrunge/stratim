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

// The Tests tab of an open step: the tests its log told, counted; those
// that did not pass, failed and flaky first; a row opens to the test's
// history in the same step of earlier pipelines and the lines of the log
// from its result on. The server reads the log a few seconds after the step
// ends: until then the tab asks again.
import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { keys } from '../../lib/api/client';
import { readTestHistory, readTests } from '../../lib/api/outputs';
import { readLog } from '../../lib/api/logs';
import type { Step, TestResult, TestRun, TestsPage } from '../../lib/api/types';
import { useCopy } from '../../lib/clipboard';
import { num } from '../../lib/model/words';
import { TERMINAL, type Kind } from '../../lib/model/kind';
import {
  countsText,
  historyDots,
  historyText,
  listed,
  splitName,
  statusQuery,
  testsState,
  type TestFilter,
} from '../../lib/model/tests';
import { Glyph, Icon } from '../glyphs';
import { withDiffs } from '../../lib/diff';
import { paint } from '../../lib/paint';
import './TestsTab.css';

/** The tests a tab lists at most; the rest are counted. */
export const TESTS_LISTED = 200;
/** The runs of a test's history shown. */
export const HISTORY_RUNS = 20;
/** How often the tab asks again while the server reads the log. */
const READ_POLL_MS = 2000;
/** The lines of the log shown before a test's result, and after it: MTR prints its diff after. */
const OUTPUT_BEFORE = 2;
const OUTPUT_AFTER = 10;

/** The kind of glyph of a test's status. */
export function testKind(status: string): Kind {
  switch (status) {
    case 'passed':
      return 'ok';
    case 'failed':
      return 'fail';
    case 'flaky':
      return 'flaky';
    case 'skipped':
    case 'disabled':
      return 'skip';
    default:
      return 'unknown';
  }
}

/**
 * The tests of a step in a filter, read once it ends and asked again while
 * the server reads its log; with where they stand.
 */
export function useStepTests(step: Step, kind: Kind, filter: TestFilter, now: number) {
  const status = statusQuery(filter);
  const ended = TERMINAL.has(kind);
  const q = useQuery({
    queryKey: keys.tests(step.id, status),
    queryFn: ({ signal }) => readTests(step.id, { status, limit: TESTS_LISTED }, signal),
    // of a run that was deleted there are none
    enabled: ended && step.there !== false,
    refetchInterval: (query) =>
      testsState(query.state.data, step, Date.now(), () => true) === 'reading' ? READ_POLL_MS : false,
  });
  return { q, state: testsState(q.data, step, now, () => ended) };
}

/** The Tests tab's label: what needs a look, or how many ran. */
export function TestsLabel({ page, reading }: { page?: TestsPage; reading: boolean }) {
  if (reading) return <Glyph kind="run" size={12} label="reading" />;
  if (!page) return null;
  const t = page.total;
  if (t.failed + t.flaky === 0) return t.passed_unlisted ? null : <span className="tt-tabn">{num(t.total)}</span>;
  return (
    <>
      {t.failed > 0 && (
        <span className="tt-tabn st-fail" title={`${t.failed} failed`}>
          <Glyph kind="fail" size={9} />
          {num(t.failed)}
        </span>
      )}
      {t.flaky > 0 && (
        <span className="tt-tabn st-flaky" title={`${t.flaky} flaky`}>
          <Glyph kind="flaky" size={9} />
          {num(t.flaky)}
        </span>
      )}
    </>
  );
}

const FILTERS: { f: TestFilter; label: string; n: (t: TestsPage['total']) => number }[] = [
  { f: 'problems', label: 'Failed & flaky', n: (t) => t.failed + t.flaky },
  { f: 'skipped', label: 'Skipped', n: (t) => t.skipped },
  { f: 'disabled', label: 'Disabled', n: (t) => t.disabled },
  { f: 'all', label: 'All not passed', n: (t) => t.failed + t.flaky + t.skipped + t.disabled },
];

const GROUPS: Record<string, string> = {
  failed: 'Failed',
  flaky: 'Flaky',
  skipped: 'Skipped',
  disabled: 'Disabled',
};

export function TestsTab({
  step,
  kind,
  now,
  onLine,
}: {
  step: Step;
  kind: Kind;
  now: number;
  /** open the Log tab at the line */
  onLine: (n: number) => void;
}) {
  const [filter, setFilter] = useState<TestFilter>('problems');
  const [search, setSearch] = useState('');
  const [open, setOpen] = useState<string | undefined>();
  const { q: tests, state } = useStepTests(step, kind, filter, now);
  const rows = useMemo(() => listed(tests.data?.results ?? [], search), [tests.data, search]);

  if (tests.isError) return <div className="tt-note bad">The tests could not be read: {String(tests.error)}</div>;
  if (state === 'running')
    return <div className="tt-note">The step runs: its tests are read from its log once it ends.</div>;
  if (state === 'reading' || !tests.data) return <div className="tt-note">Reading the test results from the log…</div>;
  if (state === 'none') return <div className="tt-note">No tests: this step's log printed no test results.</div>;

  const page = tests.data;
  const t = page.total;
  const notListed = [
    filter !== 'all' && filter !== 'problems' && t.failed + t.flaky > 0 && `${num(t.failed + t.flaky)} failed or flaky`,
    t.passed > 0 && !t.passed_unlisted && `${num(t.passed)} passed`,
    t.passed_unlisted && 'tests that passed',
    filter !== 'skipped' && filter !== 'all' && t.skipped > 0 && `${num(t.skipped)} skipped`,
    filter !== 'disabled' && filter !== 'all' && t.disabled > 0 && `${num(t.disabled)} disabled`,
  ].filter((x): x is string => !!x);
  const allPassed = filter === 'problems' && t.failed + t.flaky === 0;
  return (
    <div className="tt">
      <div className="tt-sum">
        <Glyph kind={t.failed > 0 ? 'fail' : t.flaky > 0 ? 'flaky' : 'ok'} size={16} />
        <span>{countsText(t)}</span>
        <span className="tt-fw">{page.steps.map((s) => s.framework).join(' · ')}</span>
      </div>
      {page.steps.some((s) => s.truncated) && (
        <div className="tt-note warn">The log printed more tests than are kept: some are not counted.</div>
      )}
      {allPassed ? (
        <div className="tt-calm">
          <Glyph kind="ok" size={18} />
          <span>
            {t.passed_unlisted
              ? 'No test failed. The log does not list the tests that passed.'
              : `All ${num(t.passed)} tests that ran passed`}
            {t.skipped + t.disabled > 0 && ` · ${num(t.skipped + t.disabled)} skipped or disabled`}
          </span>
          {t.skipped + t.disabled > 0 && (
            <button className="btn sm" onClick={() => setFilter('all')}>
              Show the skipped
            </button>
          )}
        </div>
      ) : (
        <>
          <div className="tt-bar">
            <div className="tt-filters" role="radiogroup" aria-label="Which tests">
              {FILTERS.map(({ f, label, n }) => (
                <button
                  key={f}
                  role="radio"
                  aria-checked={f === filter}
                  className={'btn sm' + (f === filter ? ' on' : ' quiet')}
                  onClick={() => setFilter(f)}
                >
                  {label} <span className="tt-n">{num(n(t))}</span>
                </button>
              ))}
            </div>
            <label className="tt-search">
              <Icon name="search" size={14} />
              <input
                type="search"
                placeholder="Filter tests by name"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                aria-label="Find a test by name"
              />
            </label>
          </div>
          {rows.length === 0 ? (
            <div className="tt-note">{search ? 'No test of that name among these.' : 'None.'}</div>
          ) : (
            <ul className="tt-list">
              {rows.map((r, i) => {
                const id = `${r.step_id}:${r.name}`;
                const head = i === 0 || rows[i - 1]?.status !== r.status;
                return (
                  <TestRow
                    key={id}
                    group={head ? `${GROUPS[r.status] ?? r.status}` : undefined}
                    stepId={step.id}
                    r={r}
                    open={open === id}
                    onToggle={() => setOpen(open === id ? undefined : id)}
                    onLine={onLine}
                  />
                );
              })}
            </ul>
          )}
          {page.more && (
            <div className="tt-note">
              The first {num(TESTS_LISTED)} are listed: find a test by name, or choose fewer statuses.
            </div>
          )}
        </>
      )}
      {notListed.length > 0 && !allPassed && <div className="tt-foot">{joinAnd(notListed)} are not listed</div>}
    </div>
  );
}

/** "a, b and c" */
function joinAnd(xs: string[]): string {
  return xs.length < 2 ? xs.join('') : xs.slice(0, -1).join(', ') + ' and ' + xs[xs.length - 1];
}

function TestRow({
  group,
  stepId,
  r,
  open,
  onToggle,
  onLine,
}: {
  group?: string;
  stepId: number;
  r: TestResult;
  open: boolean;
  onToggle: () => void;
  onLine: (n: number) => void;
}) {
  const [suite, test] = splitName(r);
  return (
    <>
      {group && <li className="tt-group">{group}</li>}
      <li className="tt-row">
        <button className="tt-head" aria-expanded={open} onClick={onToggle}>
          <Glyph kind={testKind(r.status)} size={14} label={r.status} />
          <span className="tt-text">
            <span className="tt-name">
              {suite && <span className="tt-suite">{suite}</span>}
              {test}
            </span>
            {r.message && <span className="tt-msg">{r.message}</span>}
          </span>
          <span className="tt-meta">
            {r.runs > 1 && <span>{r.runs} runs</span>}
            {r.duration_ms !== undefined && r.duration_ms > 0 && <span>{secs(r.duration_ms)}</span>}
          </span>
          <Icon name={open ? 'chev-d' : 'chev-r'} size={14} />
        </button>
        {open && <TestDetail stepId={stepId} r={r} onLine={onLine} />}
      </li>
    </>
  );
}

/** 0.8 s, 15m 2s */
function secs(ms: number): string {
  if (ms < 60_000) return `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)} s`;
  const s = Math.round(ms / 1000);
  return `${Math.floor(s / 60)}m ${s % 60}s`;
}

function TestDetail({ stepId, r, onLine }: { stepId: number; r: TestResult; onLine: (n: number) => void }) {
  const from = Math.max(1, r.line - OUTPUT_BEFORE);
  const output = useQuery({
    queryKey: [...keys.log(stepId), 'from', from, OUTPUT_BEFORE + OUTPUT_AFTER + 1],
    queryFn: ({ signal }) => readLog(stepId, { from, lines: r.line - from + OUTPUT_AFTER + 1, styles: 1 }, signal),
    enabled: r.line > 0,
    staleTime: Infinity,
  });
  const history = useQuery({
    queryKey: keys.testHistory(stepId, r.name, r.framework),
    queryFn: ({ signal }) => readTestHistory(stepId, r.name, r.framework, HISTORY_RUNS, signal),
    staleTime: 60_000,
  });
  const { copy, state } = useCopy();
  return (
    <div className="tt-detail">
      <div className="tt-hist">
        <span className="tt-label">Last {HISTORY_RUNS} runs of this step</span>
        {history.data ? (
          <>
            <span className="tt-dots">
              {historyDots(history.data.runs).map((run) => (
                <Dot key={run.step_id} run={run} self={run.step_id === stepId} />
              ))}
            </span>
            <span className="tt-histtext">{historyText(history.data.runs.filter((x) => x.step_id !== stepId))}</span>
          </>
        ) : (
          <span className="tt-histtext">{history.isError ? 'could not be read' : '…'}</span>
        )}
      </div>
      {r.line > 0 && (
        <pre className="tt-lines" tabIndex={0} aria-label={'The log from line ' + from}>
          {output.data
            ? withDiffs(output.data.lines).lines.map((l) => (
                <div key={l.n} className={'tt-line' + (l.n === r.line ? ' at' : '')}>
                  <span className="tt-ln">{num(l.n)}</span>
                  <span className="tx">{paint(l)}</span>
                </div>
              ))
            : output.isError
              ? 'The log could not be read.'
              : '…'}
        </pre>
      )}
      <div className="tt-acts">
        <button className="btn sm quiet" onClick={() => void copy('name', r.name)}>
          <Icon name={state('name') === 'copied' ? 'check' : 'copy'} size={13} />
          Copy name
        </button>
        {r.line > 0 && (
          <button className="btn sm" onClick={() => onLine(r.line)}>
            <Icon name="ext" size={13} />
            Open in log at line {num(r.line)}
          </button>
        )}
      </div>
    </div>
  );
}

function Dot({ run, self }: { run: TestRun; self: boolean }) {
  return (
    <span
      className={'tt-dot k-' + testKind(run.status) + (self ? ' self' : '')}
      title={`#${run.number} ${run.status}${self ? ' (this run)' : ''}`}
    />
  );
}
