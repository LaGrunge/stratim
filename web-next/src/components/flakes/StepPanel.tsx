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

// The panel of a flaky step: its last runs and why it flakes, every failure
// of it, and the task for an agent. Titles of causes and lines of logs are
// text of the build: shown as text, never as markup.
import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { q, type StepDays } from '../../lib/api/client';
import type { FlakeFailure } from '../../lib/api/generated';
import { useCopy } from '../../lib/clipboard';
import { ownArrows, useMore, withModifier } from '../../lib/focus';
import { count, dayName } from '../../lib/format';
import {
  briefLines,
  failuresOf,
  failuresSaid,
  failuresStamp,
  noFailure,
  percent,
  rangeSaid,
  sumOf,
  readStep,
  runKind,
  runSaid,
  when,
  type Step,
  type StepReport,
} from '../../lib/model/flakes';
import { daysSaid } from '../../lib/model/weeks';
import { STEP_TABS, type StepTab } from '../../lib/model/flakesQuery';
import { Glyph, Icon } from '../glyphs';
import { ReadError, Stale } from '../Report';
import { RepoTag } from '../RepoTag';
import { Excerpt } from './Excerpt';
import { How } from './How';
import { Meter, Origin, RunRef, Runs } from './parts';
import { RunStrip } from './RunStrip';
import '../Panel.css';

/** The causes listed at once. */
const CAUSES = 5;

export interface StepPanelProps {
  id: number;
  days: StepDays;
  tab: StepTab;
  /** the only day its failures are told of */
  day?: string;
  /** what the list knows of the step: its head until it is read */
  known?: Pick<Step, 'name' | 'workflow' | 'repo'>;
  /** the focus goes to the panel: it was opened, not found open */
  grab: boolean;
  onTab: (tab: StepTab, day?: string) => void;
  onClose: () => void;
}

export function StepPanel({ id, days, tab, day, known, grab, onTab, onClose }: StepPanelProps) {
  const query = useQuery({ ...q.flakyStep(id, days), select: readStep });
  const { data: r, error, dataUpdatedAt, isFetching } = query;
  const box = useRef<HTMLElement>(null);
  useEffect(() => {
    if (grab) box.current?.focus({ preventScroll: true });
  }, [grab, id]);
  const again = () => {
    box.current?.focus();
    void query.refetch();
  };
  const s = r?.step;
  const head = s ?? known;
  const gap = r && rangeSaid(r);
  return (
    <section
      className="panel fp"
      id="flaky-step"
      aria-label={head ? `Step ${head.name}` : 'Step'}
      aria-busy={!r && !error}
      data-under={id}
      data-testid="step-panel"
      tabIndex={-1}
      ref={box}
    >
      <div className="ph">
        <Glyph kind="flaky" size={16} />
        <div className="ti">
          <h2 className="a" title={head?.name}>
            {head?.name ?? 'Step'}
          </h2>
          <div className="s">
            {head && <RepoTag repo={head.repo} />}
            <span title={head?.workflow}>{head?.workflow}</span>
            {s && (
              <span className="n">
                · {`${count(s.flakes, 'flake')} in ${count(s.runs, 'run')}, ${percent(s.flakes, s.runs)}`}
              </span>
            )}
          </div>
        </div>
        <button type="button" className="btn sm quiet" aria-label="Close" onClick={onClose}>
          <Icon name="x" size={15} />
          <kbd>Esc</kbd>
        </button>
      </div>
      <Tabs tab={tab} failures={s && failuresOf(s)} onTab={onTab} />
      <div className="tp" role="tabpanel" id="step-tabpanel" aria-labelledby={'step-tab-' + tab}>
        {tab === 'brief' ? (
          <Brief id={id} days={days} stamp={r && failuresStamp(r)} />
        ) : r ? (
          <div className="pb" key={tab}>
            {error && <Stale at={dataUpdatedAt} error={error} busy={isFetching} onRetry={again} />}
            {gap && <p className="fk-n">{gap}</p>}
            {tab === 'failures' ? (
              <Failures r={r} days={days} day={day} onDay={() => onTab('failures')} />
            ) : (
              <Overview key={id} r={r} onTab={onTab} />
            )}
          </div>
        ) : error ? (
          <div className="pb">
            <ReadError what="The step" error={error} busy={isFetching} onRetry={again} />
          </div>
        ) : (
          <p className="fk-n" role="status">
            Reading the step…
          </p>
        )}
      </div>
    </section>
  );
}

const TAB_NAME: Record<StepTab, string> = {
  overview: 'Overview',
  failures: 'Every failure',
  brief: 'Brief for an agent',
};

function Tabs({ tab, failures, onTab }: { tab: StepTab; failures?: number; onTab: (tab: StepTab) => void }) {
  const key = (e: KeyboardEvent<HTMLElement>) => {
    const by = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
    if (!by || withModifier(e)) return;
    e.preventDefault();
    const to = (STEP_TABS.indexOf(tab) + by + STEP_TABS.length) % STEP_TABS.length;
    e.currentTarget.querySelectorAll('button')[to]?.focus();
    onTab(STEP_TABS[to]!);
  };
  return (
    <div className="tabs" role="tablist" aria-label="Of the step" onKeyDown={key}>
      {STEP_TABS.map((t) => (
        <button
          key={t}
          type="button"
          role="tab"
          id={'step-tab-' + t}
          aria-selected={t === tab}
          aria-controls="step-tabpanel"
          tabIndex={t === tab ? 0 : -1}
          className={t === tab ? 'on' : undefined}
          onClick={() => onTab(t)}
        >
          {TAB_NAME[t]}
          {t === 'failures' && failures !== undefined && <span className="i3">{failures}</span>}
        </button>
      ))}
    </div>
  );
}

function Overview({ r, onTab }: { r: StepReport; onTab: (tab: StepTab) => void }) {
  const { step: s, first, recent, latest } = r;
  const days = daysSaid(r);
  const failures = failuresOf(s);
  return (
    <>
      <h3>
        {recent.length === 1 ? 'The last run' : `Last ${recent.length} runs`}
        {first && (
          <span>
            first flake {sumOf(r)}: {when(first.failed_at)[0]},{' '}
            <span className="mono">{first.commit?.slice(0, 7)}</span>
          </span>
        )}
      </h3>
      {recent.length ? <RunStrip runs={recent} repo={s.repo} /> : <p className="fk-n">No run of it is kept.</p>}
      {s.flakes > 0 ? (
        <Causes r={r} />
      ) : (
        <p className="fk-n">
          No flake of it was seen in {days}.
          {s.unknownRuns > 0 && ` The code of ${count(s.unknownRuns, 'run')} is not known: no flake is told in those.`}
        </p>
      )}
      {failures > 0 && (
        <>
          <h3>
            {latest.length > 0 ? 'Latest flakes' : 'Failures'}
            <button type="button" className="lnk end" onClick={() => onTab('failures')}>
              Every failure, {failures}
            </button>
          </h3>
          {latest.map((f) => (
            <Failure key={f.failed?.step_id} f={f} />
          ))}
        </>
      )}
    </>
  );
}

function Causes({ r }: { r: StepReport }) {
  const [chosen, setChosen] = useState<string>();
  const { all, box, more } = useMore<HTMLDivElement>('.cl');
  const c = r.causes.find((c) => c.signature === chosen) ?? r.causes[0];
  const most = Math.max(r.causes[0]?.flakes ?? 0, r.withoutCause);
  // one more is shown rather than a line that says so
  const shown = all || r.causes.length <= CAUSES + 1 ? r.causes : r.causes.slice(0, CAUSES);
  const rest = r.causes.length - shown.length;
  return (
    <>
      <h3>
        Why it flakes <How of="causes" />
        <span>first causes, alike ones together</span>
      </h3>
      <div className="cls" ref={box}>
        {shown.map((k, i) => (
          <button
            key={k.signature}
            type="button"
            className={'cl' + (k === c ? ' on' : '')}
            aria-pressed={k === c}
            onClick={() => setChosen(k.signature)}
          >
            {i === 0 ? <Glyph kind="cause" size={12} /> : <span />}
            <span className="t">{k.signature}</span>
            <Meter part={k.flakes / most} />
            <b>{k.flakes}</b>
          </button>
        ))}
        {r.withoutCause > 0 && (
          <div className="cl">
            <span />
            <span className="t i3">no cause found in the log</span>
            <Meter part={r.withoutCause / most} />
            <b>{r.withoutCause}</b>
          </div>
        )}
        {rest > 0 && (
          <button type="button" className="lnk cl-m" onClick={() => more(shown.length)}>
            {count(rest, 'more cause')}
          </button>
        )}
      </div>
      {c && (
        <div className="ex2" data-testid="cause-log">
          <div className="xh">
            <span>
              Log of <RunRef f={c.example} /> around the cause
            </span>
            <RunRef f={c.example}>Failing log</RunRef>
            {c.example.passed && (
              <RunRef f={c.example} passed>
                Passing log
              </RunRef>
            )}
          </div>
          <Excerpt key={c.signature} f={c.example} kept={c.excerpt} />
        </div>
      )}
    </>
  );
}

function Failures({ r, days, day, onDay }: { r: StepReport; days: StepDays; day?: string; onDay: () => void }) {
  const {
    data,
    error,
    isPending,
    isFetching,
    isFetchingNextPage,
    isFetchNextPageError,
    hasNextPage,
    fetchNextPage,
    refetch,
    dataUpdatedAt,
  } = useInfiniteQuery(q.flakeFailures(r.step.id, days, day, failuresStamp(r)));
  // once the step tells of others, those read before stand until the new are in
  const of = [r.step.id, days.days, days.manual, day].join();
  const last = useRef<{ of: string; items: FlakeFailure[]; at: number }>(undefined);
  if (data) last.current = { of, items: data.pages.flatMap((p) => p.items ?? []), at: dataUpdatedAt };
  const kept = last.current?.of === of ? last.current : undefined;
  const items = kept?.items ?? [];
  const list = useRef<HTMLDivElement>(null);
  // the next page: once drawn, the focus goes on to its first failure
  const from = useRef<number>(undefined);
  const next = () => {
    from.current = items.length;
    void fetchNextPage();
  };
  const { length } = items;
  useLayoutEffect(() => {
    if (from.current === undefined || length <= from.current) return;
    const first = list.current?.querySelectorAll('.fl2')[from.current];
    first?.querySelector<HTMLElement>('a, button')?.focus();
    from.current = undefined;
  }, [length]);
  return (
    <div data-testid="failures" ref={list}>
      <p className="fk-n">
        {day ? (
          <>
            Failures of the pipelines of <b>{dayName(day)}</b>, the newest first.{' '}
            <button type="button" className="lnk" onClick={onDay}>
              All {r.dates.length} days
            </button>
          </>
        ) : (
          `${failuresSaid(r.step)} ${sumOf(r)}, the newest first.`
        )}{' '}
        A number opens the log of the step. Times are UTC.
      </p>
      {error && !isFetchNextPageError && kept && (
        <Stale at={kept.at} error={error} busy={isFetching} onRetry={() => void refetch()} />
      )}
      {items.map((f) => (
        <Failure key={f.failed?.step_id} f={f} cause />
      ))}
      {isPending && !kept && (
        <p className="fk-n" role="status">
          Reading the failures…
        </p>
      )}
      {error && !isFetching && (isFetchNextPageError || !kept) && (
        <p className="rp-old" role="alert">
          {isFetchNextPageError ? 'More' : 'The'} failures could not be read: {error.message}.{' '}
          <button type="button" onClick={() => (isFetchNextPageError ? next() : void refetch())}>
            Try again
          </button>
        </p>
      )}
      {data && !items.length && (
        <p className="fk-n">{day ? noFailure(r, day) : `It did not fail in ${daysSaid(r)}.`}</p>
      )}
      {hasNextPage && !error && (
        <button
          type="button"
          className="btn sm"
          aria-disabled={isFetchingNextPage}
          onClick={() => !isFetchingNextPage && next()}
        >
          {isFetchingNextPage ? 'Reading…' : 'Older failures'}
        </button>
      )}
    </div>
  );
}

function Failure({ f, cause = false }: { f: FlakeFailure; cause?: boolean }) {
  const [open, setOpen] = useState(false);
  const [date, time] = when(f.failed_at);
  const kind = runKind(f.outcome);
  const note: ReactNode =
    kind === 'fail'
      ? 'has not passed on this code'
      : kind === 'unknown'
        ? 'not told apart: its code is not known'
        : undefined;
  return (
    <div className="fl2" data-outcome={f.outcome}>
      <Glyph
        kind={kind}
        size={12}
        label={kind === 'flaky' ? 'flake' : kind === 'fail' ? 'real failure' : 'code not known'}
      />
      <time dateTime={f.failed_at}>
        {date}
        <small>{time}</small>
      </time>
      <div className="x">
        <div className="l1">
          <Runs f={f} />
          {note && <span className="i3">{note}</span>}
        </div>
        <small>
          <Origin f={f} />
          <span className="mono" title={f.commit}>
            {f.commit?.slice(0, 7)}
          </span>
          {kind !== 'unknown' && <span>{runSaid(f)}</span>}
        </small>
        {cause && f.cause?.title && <small className="cz">{f.cause.title}</small>}
      </div>
      <button type="button" className="btn sm quiet" aria-expanded={open} onClick={() => setOpen(!open)}>
        Excerpt
      </button>
      {open && (
        <div className="ex2">
          <Excerpt f={f} />
        </div>
      )}
    </div>
  );
}

function Brief({ id, days, stamp }: { id: number; days: StepDays; stamp?: string }) {
  const { data, dataUpdatedAt, error, isFetching, refetch } = useQuery(q.flakyBrief(id, days));
  // it tells the numbers of the step: read again as they change
  const of = useRef(stamp);
  useEffect(() => {
    if (of.current !== undefined && of.current !== stamp) void refetch();
    of.current = stamp;
  }, [stamp, refetch]);
  const { copy, state } = useCopy();
  const copied = state('brief');
  const text = data?.text;
  if (text === undefined)
    return error ? (
      <div className="pb">
        <ReadError what="The brief" error={error} busy={isFetching} onRetry={() => void refetch()} />
      </div>
    ) : (
      <p className="fk-n" role="status">
        Writing the brief…
      </p>
    );
  return (
    <div className="bf">
      {error && <Stale at={dataUpdatedAt} error={error} busy={isFetching} onRetry={() => void refetch()} />}
      <div className="bfh">
        <span>
          Markdown with links to the logs, for a coding agent to look for the cause. It quotes text of the build.
        </span>
        <button type="button" className="btn pri sm" onClick={() => void copy('brief', text)}>
          <Icon name={copied === 'copied' ? 'check' : 'copy'} size={15} />
          {copied === 'copied' ? 'Copied' : copied === 'failed' ? 'Could not copy' : 'Copy'}
        </button>
        <span className="vh" role="status">
          {copied === 'copied' ? 'Copied' : copied === 'failed' ? 'Could not copy' : ''}
        </span>
      </div>
      <pre className="mono" onKeyDown={ownArrows} tabIndex={0} aria-label="The brief" data-testid="brief">
        {briefLines(text).map((l, i) => (
          <span key={i} className={l.look}>
            {l.text + '\n'}
          </span>
        ))}
      </pre>
    </div>
  );
}
