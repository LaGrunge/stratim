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

// Where the time goes: the agent time by workflow, event or architecture,
// the most first. A workflow opens its steps, read then; a row that is open
// is told apart in the chart above.
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Icon } from '../glyphs';
import { reportsQ } from '../../lib/api/reports';
import { focusRow, useMore } from '../../lib/focus';
import { count, hours, long } from '../../lib/format';
import { useShortcuts } from '../../lib/hooks';
import { more, readSteps, slower, type Row, type Stats } from '../../lib/model/stats';
import type { Cut } from '../../lib/model/statsQuery';
import { daysSaid, lastWeeks } from '../../lib/model/weeks';
import { reasonOf } from '../../lib/reason';
import { Spark } from '../charts/Spark';
import { RepoTag } from '../RepoTag';
import { Segments } from '../Segments';
import { How } from './How';
import { Stale } from '../Report';
import { Change, EVENT_ICON } from './parts';
import type { TimeMapProps } from './TimeMap';

/** The steps listed at once; the rest behind a line that sums them. */
const STEPS = 7;

/** The map has code of its own, read when it is first shown: most look at the list. */
let TimeMap: typeof import('./TimeMap').default | undefined;
export const readMap = () => import('./TimeMap').then((m) => void (TimeMap = m.default));

type Code = 'here' | 'away' | 'none';

/** The map once its code is there. A read that failed is not kept: it is tried again when the map is shown again, or asked for. */
function MapOf(props: TimeMapProps) {
  const [code, setCode] = useState<Code>(TimeMap ? 'here' : 'away');
  const [focused, setFocused] = useState(props.focused);
  useEffect(() => {
    if (code !== 'away') return;
    let on = true;
    const then = (c: Code) => () => on && setCode(c);
    readMap().then(then('here'), then('none'));
    return () => void (on = false);
  }, [code]);
  if (code === 'here' && TimeMap) return <TimeMap {...props} focused={focused} />;
  if (code === 'away') return <div className="card tm-wait" aria-busy="true" />;
  return (
    <p className="card tb-e" role="alert">
      The map could not be loaded. The list has the same numbers.{' '}
      <button
        type="button"
        className="lnk"
        onClick={() => {
          setFocused(props.open ?? '');
          setCode('away');
        }}
      >
        Try again
      </button>
    </p>
  );
}

const HEAD: Record<Cut, string> = { workflow: 'Workflow', event: 'Started by', arch: 'Architecture' };

export interface WhereProps {
  s: Stats;
  by: Cut;
  superseded: boolean;
  /** as a map, not as a list */
  map: boolean;
  /** the key of the row that is open */
  open?: string;
  /** the workflows listed at once */
  limit: number;
  onCut: (by: Cut) => void;
  onMode: (superseded: boolean) => void;
  onOpen: (key: string | undefined) => void;
  onMap: (map: boolean) => void;
}

/** The rows of a cut, the most of what is asked for first; without any of it, a row is left out. */
export function rowsOf(s: Stats, by: Cut, superseded: boolean): Row[] {
  const rows = { workflow: s.workflows, event: s.events, arch: s.archs }[by];
  return superseded ? mostSuperseded(rows) : rows;
}
const mostSuperseded = (rows: readonly Row[]) =>
  rows.filter((r) => r.supersededTotal > 0).sort((a, b) => b.supersededTotal - a.supersededTotal);

const sum = (rows: readonly Row[], superseded: boolean) =>
  rows.reduce((a, r) => a + (superseded ? r.supersededTotal : r.total), 0);

export function Where({ s, by, superseded, map, open, limit, onCut, onMode, onOpen, onMap }: WhereProps) {
  const { all, box, more: showAll } = useMore<HTMLDivElement>('[data-row]');
  const rows = rowsOf(s, by, superseded);
  const n = s.dates.length;
  const workflows = by === 'workflow';
  // one row more is shown rather than a line that says so; an open one always is
  const cut = !workflows || all || rows.length <= limit + 1 ? rows.length : limit;
  const at = open === undefined ? -1 : rows.findIndex((r) => r.key === open);
  // one opened below the cut stays once it is closed: the focus is on it
  const view = by + superseded;
  const reach = useRef({ view, n: 0 });
  if (reach.current.view !== view) reach.current = { view, n: 0 };
  reach.current.n = Math.max(reach.current.n, at + 1);
  const shown = rows.slice(0, Math.max(cut, reach.current.n));
  const rest = rows.slice(shown.length);
  const whole = sum(rows, superseded);
  const max = rows[0] ? (superseded ? rows[0].supersededTotal : rows[0].total) : 0;
  // by hand, not as the page was opened
  const was = useRef(map);
  const switched = useRef(false);
  if (was.current !== map) switched.current = true;
  // the row with the focus is gone with its view: on to the same one in the other
  const body = useRef<HTMLDivElement>(null);
  const held = useRef<string>(undefined);
  useShortcuts({
    v: () => {
      const now = document.activeElement;
      const key = (now as HTMLElement | null)?.dataset.row;
      if (body.current?.contains(now)) held.current = (rows.some((r) => r.key === key) ? key : open) ?? '';
      onMap(!map);
    },
  });
  useLayoutEffect(() => {
    if (!map && held.current !== undefined) focusRow(held.current);
    // the map has it by now, as `focused`
    held.current = undefined;
  }, [map]);
  return (
    <>
      <div className="sec-h">
        <h2>
          Where the time goes <How of="where" days={n} />
        </h2>
        <Segments
          label="Shown as"
          value={map ? 'map' : 'list'}
          options={[
            ['list', 'List'],
            ['map', 'Map'],
          ]}
          onChange={(v) => onMap(v === 'map')}
        />
        <div className="end">
          <Segments
            label="Time"
            value={superseded ? 'superseded' : 'time'}
            options={[
              ['time', 'Agent time'],
              ['superseded', 'Superseded'],
            ]}
            onChange={(v) => onMode(v === 'superseded')}
          />
          <Segments
            label="Cut by"
            value={by}
            options={[
              ['workflow', 'Workflow'],
              ['event', 'Event'],
              ['arch', 'Architecture'],
            ]}
            onChange={onCut}
          />
        </div>
      </div>
      <div ref={body}>
        {map && rows.length > 0 ? (
          <MapOf {...{ s, rows, by, superseded, open, onOpen }} switched={switched.current} focused={held.current} />
        ) : (
          <div className="card tb" data-testid="where" ref={box}>
            <div className="tb-h" aria-hidden="true">
              <span />
              <span>{HEAD[by]}</span>
              <span>{superseded ? 'Superseded time' : 'Agent time'}</span>
              <span />
              <span className="r x">Runs</span>
              <span className="x">{workflows && !superseded ? `${n} days` : ''}</span>
              <span className="r">{superseded ? 'Of its time' : workflows ? 'Median' : 'Share'}</span>
              <span className="r">Change</span>
            </div>
            {!rows.length && (
              <p className="tb-e">
                {superseded ? `Nothing was superseded in ${daysSaid(s)}.` : `No workflow ran in ${daysSaid(s)}.`}
              </p>
            )}
            {shown.map((r) => {
              const on = r.key === open;
              return (
                <div key={r.key}>
                  <button
                    type="button"
                    className={'tr' + (on ? ' on' : '')}
                    aria-expanded={workflows ? on : undefined}
                    aria-pressed={workflows ? undefined : on}
                    onClick={() => onOpen(on ? undefined : r.key)}
                    data-row={r.key}
                  >
                    {workflows ? <Icon name="chev-r" size={14} /> : <span />}
                    <span className="nm" title={r.repo ? `${r.repo} · ${r.name}` : r.name}>
                      {r.repo !== undefined && <RepoTag repo={r.repo} />}
                      {by === 'event' && <Icon name={EVENT_ICON[r.key] ?? 'pipes'} />}
                      <b>{r.name}</b>
                    </span>
                    <Cells r={r} max={max} superseded={superseded} whole={whole} counted={s.counted} />
                  </button>
                  {on && workflows && <Steps row={r} days={n} superseded={superseded} />}
                </div>
              );
            })}
            {rest.length > 0 && (
              <button type="button" className="more" onClick={() => showAll(shown.length)} data-testid="more-workflows">
                <Icon name="chev-d" size={14} />
                {count(rest.length, 'more workflow')} <span className="i3">{hours(sum(rest, superseded))}</span>
              </button>
            )}
          </div>
        )}
      </div>
    </>
  );
}

/** The cells of a row after its name: the bar, the time, the runs, and what they say of the last week. */
function Cells({
  r,
  max,
  superseded,
  whole,
  counted,
}: {
  r: Row;
  max: number;
  superseded: boolean;
  /** all the rows together, for the share of one without medians */
  whole: number;
  counted: number;
}) {
  const m = r.medians;
  return (
    <>
      <Bar r={r} max={max} superseded={superseded} />
      <span className="r h">{hours(superseded ? r.supersededTotal : r.total)}</span>
      <span className="r m x">{superseded ? r.supersededRuns : r.runs}</span>
      <span className="x">{m && !superseded && <Spark days={m.days} label="Median by day" format={long} />}</span>
      <span className="r m">
        {superseded ? percent(r.supersededTotal, r.total) : m ? long(m.now) : percent(r.total, whole)}
      </span>
      <Change
        className="r c"
        said={
          m && !superseded ? slower(m.now, m.before) : more(...lastWeeks(superseded ? r.superseded : r.agent, counted))
        }
      />
    </>
  );
}

const percent = (a: number, b: number) => (b ? Math.round((a / b) * 100) + '%' : '–');

/** The time of a row on the scale of the longest one; its superseded part hatched, when it can be seen. */
function Bar({ r, max, superseded }: { r: Row; max: number; superseded: boolean }) {
  const share = (s: number) => (max ? (s / max) * 100 : 0);
  const part = share(r.supersededTotal);
  if (superseded)
    return (
      <span className="sx-bar">
        <i className="h" style={{ width: part + '%' }} />
      </span>
    );
  const told = part > 0.4;
  return (
    <span className="sx-bar">
      <i style={{ width: `calc(${share(told ? r.total - r.supersededTotal : r.total)}% - ${told ? 2 : 0}px)` }} />
      {told && <i className="h" style={{ width: part + '%' }} />}
    </span>
  );
}

function Steps({ row, days, superseded }: { row: Row; days: number; superseded: boolean }) {
  const { all, box, more: showAll } = useMore<HTMLDivElement>('.tr');
  const { data, dataUpdatedAt, error, isPending, isFetching, refetch } = useQuery({
    ...reportsQ.statsSteps(row.repoId ?? 0, row.name, days),
    select: readSteps,
  });
  // the button goes once they are read: the focus is on the row meanwhile
  const again = () => {
    focusRow(row.key);
    void refetch();
  };
  if (isPending)
    return (
      <div className="stp" aria-busy="true">
        <p className="stp-n">Reading the steps…</p>
      </div>
    );
  if (!data)
    return (
      <div className="stp" role="alert" data-under={row.key}>
        <p className="stp-n">
          The steps could not be read: {reasonOf(error)}{' '}
          <button type="button" onClick={again}>
            Try again
          </button>
        </p>
      </div>
    );
  const steps = superseded ? mostSuperseded(data.rows) : data.rows;
  const shown = all || steps.length <= STEPS + 1 ? steps : steps.slice(0, STEPS);
  const rest = steps.slice(shown.length);
  const max = steps[0] ? (superseded ? steps[0].supersededTotal : steps[0].total) : 0;
  return (
    <div className="stp" data-testid="steps" data-under={row.key} ref={box}>
      {error && <Stale at={dataUpdatedAt} error={error} busy={isFetching} onRetry={again} />}
      {!steps.length && <p className="stp-n">{superseded ? 'No step was superseded.' : 'No step ran.'}</p>}
      {shown.map((s) => (
        <div key={s.key} className="tr" tabIndex={-1}>
          <span />
          <span className="nm">
            <span className="mono" title={s.name}>
              {s.name}
            </span>
          </span>
          <Cells r={s} max={max} superseded={superseded} whole={0} counted={data.counted} />
        </div>
      ))}
      {rest.length > 0 && (
        <p className="stp-n">
          <button type="button" onClick={() => showAll(shown.length)}>
            {count(rest.length, 'shorter step')} · {hours(sum(rest, superseded))}
          </button>
        </p>
      )}
    </div>
  );
}
