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

// The failures of a step, the newest first, a page at a time.
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { useInfiniteQuery } from '@tanstack/react-query';
import { q, type StepDays } from '../../lib/api/client';
import { dayName } from '../../lib/format';
import {
  failuresSaid,
  failuresStamp,
  noFailure,
  readFailures,
  sumOf,
  when,
  type Failure,
  type StepReport,
} from '../../lib/model/flakes';
import { daysSaid } from '../../lib/model/weeks';
import { Glyph } from '../glyphs';
import { Stale } from '../Report';
import { Excerpt } from './Excerpt';
import { Origin, Runs } from './parts';
import './Failures.css';

export function Failures({ r, days, day, onDay }: { r: StepReport; days: StepDays; day?: string; onDay: () => void }) {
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
  const last = useRef<{ of: string; items: Failure[]; at: number }>(undefined);
  if (data) last.current = { of, items: readFailures(data.pages), at: dataUpdatedAt };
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
            Failures of the pipelines of <b>{dayName(day)}</b>, the newest first.
          </>
        ) : (
          `${failuresSaid(r.step)} ${sumOf(r)}, the newest first.`
        )}{' '}
        A number opens the log of the step. Times are UTC.{' '}
        {day && (
          <button type="button" className="lnk" onClick={onDay}>
            All {r.dates.length} days
          </button>
        )}
      </p>
      {error && !isFetchNextPageError && kept && (
        <Stale at={kept.at} error={error} busy={isFetching} onRetry={() => void refetch()} />
      )}
      {items.map((f) => (
        <FailureRow key={f.failed.step} f={f} cause />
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

export function FailureRow({ f, cause = false }: { f: Failure; cause?: boolean }) {
  const [open, setOpen] = useState(false);
  const [date, time] = when(f.at);
  const { kind } = f;
  const note: ReactNode =
    kind === 'fail'
      ? 'has not passed on this code'
      : kind === 'unknown'
        ? 'not told apart: its code is not known'
        : undefined;
  return (
    <div className="fl2" data-outcome={kind}>
      <Glyph
        kind={kind}
        size={12}
        label={kind === 'flaky' ? 'flake' : kind === 'fail' ? 'real failure' : 'code not known'}
      />
      <time dateTime={f.at}>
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
            {f.commit.slice(0, 7)}
          </span>
          {kind !== 'unknown' && <span>{f.nth}</span>}
        </small>
        {cause && f.cause && <small className="cz">{f.cause}</small>}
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
