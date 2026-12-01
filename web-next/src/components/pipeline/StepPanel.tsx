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

// The panel of an open step: its header, tabs, the cause banner and the log.
import { useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { api, keys, LOG_PAGE, q } from '../../lib/api/client';
import type { Cause, PipelineSummary, Step } from '../../lib/api/types';
import { human, num, statusWord, stepKind, stepSeconds, TERMINAL } from '../../lib/model/pipeline';
import { Glyph, Icon } from '../glyphs';
import { LogView, type LogHandle } from './LogView';
import './StepPanel.css';

const TABS = ['Log', 'History', 'Tests', 'Timing', 'Artifacts', 'Environment'] as const;
type Filter = 'all' | 'cause' | 'errors';
/** Asks of one search, each going on from where the server stopped the last. */
const MAX_GREP_ASKS = 25;

export function StepPanel({
  step,
  cause,
  sameIn,
  line,
  onClose,
  now,
}: {
  p: PipelineSummary;
  step: Step;
  cause?: Cause;
  sameIn: Step[];
  line?: number;
  onClose: () => void;
  now: number;
}) {
  const [tab, setTab] = useState<(typeof TABS)[number]>('Log');
  const kind = stepKind(step);
  const failed = kind === 'fail';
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
  // the page of the line to open at is asked at once, with the meta, not
  // after it: opening at the cause is one round trip
  useState(() => {
    const at = line ?? cause?.line;
    if (at) void qc.prefetchQuery(q.logPage(step.id, Math.floor((at - 1) / LOG_PAGE), running));
  });
  // explain gives the line count and every cause (minimap ticks); a step that
  // did not fail is asked its log meta instead
  const explain = useQuery({ ...q.explain(step.id), enabled: failed });
  const meta = useQuery(q.logMeta(step.id, running));
  const lineCount = meta.data?.line_count ?? (explain.data?.line_count || undefined);
  const causeLine = cause?.line ?? explain.data?.causes[0]?.line;
  const ticks = explain.data?.causes.map((c) => c.line).filter((n): n is number => !!n) ?? [];
  const others = sameIn.filter((s) => s.id !== step.id);

  const logRef = useRef<LogHandle>(null);
  const grepRef = useRef<HTMLInputElement>(null);
  const [grep, setGrep] = useState('');
  const [grepNote, setGrepNote] = useState('');
  const [filter, setFilter] = useState<Filter>(line || causeLine ? 'cause' : 'all');
  const navigate = useNavigate({ from: '/r/$owner/$repo/p/$number' });
  const setLine = (n: number) => void navigate({ search: (s) => ({ ...s, L: n }), replace: true });

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === '/' && (e.target as HTMLElement).tagName !== 'INPUT') {
        e.preventDefault();
        grepRef.current?.focus();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  // one search at a time: a new one (or leaving the step) cancels the last
  const search = useRef<AbortController | null>(null);
  useEffect(() => () => search.current?.abort(), []);
  const findNext = async () => {
    const text = grep.trim();
    if (!text) return;
    search.current?.abort();
    const ctl = new AbortController();
    search.current = ctl;
    setGrepNote('searching…');
    let from = (logRef.current?.centerLine() ?? 0) + 1;
    try {
      // the server stops a search after a while: go on from where it stopped
      for (let ask = 0; ask < MAX_GREP_ASKS; ask++) {
        const w = await api.log(
          step.id,
          { grep: text, ignore_case: true, from, lines: 1, max_bytes: 4096 },
          ctl.signal,
        );
        if (ctl.signal.aborted) return;
        const hit = w.lines.find((l) => l.match !== false);
        if (hit) {
          setGrepNote('');
          logRef.current?.goTo(hit.n);
          setLine(hit.n);
          return;
        }
        if (w.stopped_by !== 'timeout' || !w.next_from) break;
        from = w.next_from;
      }
      setGrepNote('no match below');
    } catch (e) {
      if (!ctl.signal.aborted) setGrepNote('search failed: ' + (e instanceof Error ? e.message : String(e)));
    }
  };

  const nextError = () => {
    const at = logRef.current?.centerLine() ?? 0;
    const next = ticks.find((n) => n > at) ?? ticks[0];
    if (next) {
      logRef.current?.goTo(next);
      setLine(next);
    }
  };

  const secs = stepSeconds(step, now);
  const mb = meta.data ? (meta.data.bytes / 1048576).toFixed(1) : '';
  return (
    <section className="panel" aria-label={'Step ' + step.name}>
      <div className="ph">
        <Glyph kind={kind} size={18} />
        <div className="ti">
          <div className="a">
            <span>{step.workflow} ›</span> {step.name}
          </div>
          <div className="s">
            <b style={{ color: failed ? 'var(--fail)' : undefined, fontWeight: 650 }}>
              {statusWord(step.status, kind)}
            </b>
            {step.exit_code !== undefined && ` · exit ${step.exit_code}`}
            {secs !== undefined && ` · ${human(secs)}`}
            {step.attempts && step.attempts > 1 ? ` · ${step.attempts} tries` : ''}
          </div>
        </div>
        <button className="btn sm" title="Not in the spike">
          <Icon name="restart" size={15} />
          Restart step
        </button>
        <button className="btn sm icon quiet" aria-label="Full screen" title="Full screen (z)">
          <Icon name="expand" size={15} />
        </button>
        <button className="btn sm quiet" title="Close" onClick={onClose}>
          <Icon name="x" size={15} />
          <kbd>Esc</kbd>
        </button>
      </div>
      <div className="tabs" role="tablist">
        {TABS.map((t) => (
          <button
            key={t}
            role="tab"
            aria-selected={t === tab}
            className={t === tab ? 'on' : undefined}
            onClick={() => setTab(t)}
          >
            {t}
          </button>
        ))}
      </div>
      {tab !== 'Log' ? (
        <div className="stub">{tab}: not built in the U0 spike.</div>
      ) : (
        <>
          {failed && (
            <div className="pc" data-testid="cause-banner">
              <Glyph kind="cause" size={16} />
              <div className="x">
                <div className="a">
                  <b>First cause</b> · {cause ? cause.title : 'looking for it in the log…'}
                </div>
                <div className="s">
                  <span>
                    {cause && `${cause.kind} · confidence ${cause.confidence}`}
                    {causeLine && lineCount ? ` · line ${num(causeLine)} of ${num(lineCount)}` : ''}
                    {others.length > 0 && ` · same cause on ${others.map((s) => s.workflow).join(', ')}`}
                  </span>
                  <button className="btn sm" title="Not in the spike">
                    <Icon name="compare" size={15} />
                    Compare
                  </button>
                  <button className="btn sm" title="Not in the spike">
                    <Icon name="brief" size={15} />
                    Brief for an agent
                  </button>
                </div>
              </div>
            </div>
          )}
          <div className="hist">
            <span className="lbl">Last 20 runs</span>
            <span>step history is not in API v2 yet</span>
          </div>
          <div className="tb">
            <label className="grep">
              <Icon name="search" size={14} />
              <input
                ref={grepRef}
                placeholder="grep"
                value={grep}
                onChange={(e) => {
                  setGrep(e.target.value);
                  setGrepNote('');
                }}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') void findNext();
                }}
                aria-label="Find in the log"
              />
              <kbd>/</kbd>
            </label>
            <div className="seg" role="group" aria-label="Lines">
              <button className={filter === 'all' ? 'on' : undefined} onClick={() => setFilter('all')}>
                All
              </button>
              <button
                className={filter === 'cause' ? 'on' : undefined}
                disabled={!causeLine}
                onClick={() => {
                  setFilter('cause');
                  if (causeLine) {
                    logRef.current?.goTo(causeLine);
                    setLine(causeLine);
                  }
                }}
              >
                Around cause
              </button>
              <button
                className={filter === 'errors' ? 'on' : undefined}
                onClick={() => {
                  setFilter('errors');
                  nextError();
                }}
              >
                Errors<span className="i3">{ticks.length}</span>
              </button>
            </div>
            <span className="info">
              {grepNote ||
                (lineCount !== undefined ? `${num(lineCount)} lines${mb ? ` · ${mb} MB` : ''}` : 'reading the log…')}
            </span>
          </div>
          {lineCount !== undefined ? (
            <LogView
              ref={logRef}
              stepId={step.id}
              lineCount={lineCount}
              causeLine={causeLine}
              start={line ?? causeLine ?? 1}
              selected={line}
              ticks={ticks}
              running={running}
              grep={grep.trim()}
              onSelect={setLine}
            />
          ) : (
            <div className="logw" />
          )}
        </>
      )}
    </section>
  );
}
