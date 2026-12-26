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

// What a row of the pull requests opens into: why it is red, the checks of
// its head and its last runs. The causes and the checks are the list's, at
// once; the runs and the durations are read when it opens.
import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { q } from '../../lib/api/client';
import type { PullDetail, WorkflowCell } from '../../lib/api/types';
import { forgeName } from '../../lib/forge';
import { causeLink } from '../../lib/causeLink';
import { pullLink, runLink, startLink } from '../../lib/links';
import { clock, KIND_WORD } from '../../lib/model/words';
import { kindOf, kindOfCell, type Kind } from '../../lib/model/kind';
import { MAX_LISTED_CHECKS, type PullItem } from '../../lib/model/pullList';
import { type PullState } from '../../lib/model/pullsSearch';
import { elseOf, reminderOf, whyWait, type PullWait } from '../../lib/model/pullWaits';
import { kindBefore } from '../../lib/model/firstCause';
import { causeGroups, runWord, stopError, type HeadLine } from '../../lib/model/pulls';
import { shortAge, shortAgo } from '../../lib/time';
import { reasonOf } from '../../lib/reason';
import { MoreFailed } from '../MoreFailed';
import { useName } from '../Names';
import { Glyph, Icon } from '../glyphs';

const MAX_RUNS = 6;
const MAX_CHECKS = 12;

type Check = Pick<WorkflowCell, 'name' | 'status'> & Partial<WorkflowCell>;

const s = (n: number) => (n === 1 ? '' : 's');

export function PullDetails({ it, w, me, now }: { it: PullItem; w: PullWait; me: string | undefined; now: number }) {
  const { p, line } = it;
  const detail = useQuery(q.pull(p.repo, p.number));
  const cause = causeLink(p);
  const red = line.t === 'error' || !!p.head?.failed_steps?.length;
  const times = [
    p.since && `In this state for ${shortAge(p.since, now)}`,
    p.created_at && `Opened ${shortAgo(p.created_at, now)}`,
    p.updated_at && `updated ${shortAgo(p.updated_at, now)}`,
    p.head?.warnings && `${p.head.warnings} config warning${s(p.head.warnings)}`,
  ];
  return (
    <div className={'xd' + (red ? '' : ' two')} data-testid="pull-details">
      <Tells it={it} w={w} me={me} now={now} />
      {line.t === 'error' ? <Stopped line={line} /> : red && <Causes it={it} />}
      <Checks it={it} {...checksOf(it, detail.data, detail.isError)} />
      <Runs
        repo={p.repo}
        d={detail.data}
        now={now}
        error={detail.isError ? reasonOf(detail.error) : undefined}
        retry={() => void detail.refetch()}
      />
      <div className="xf">
        <span>{times.filter(Boolean).join(' · ')}</span>
        <span className="sp" />
        {cause && (
          <Link {...cause} className="btn sm" data-testid="open-cause">
            {line.t === 'error' ? 'Open error' : 'Open first cause'} <kbd>c</kbd>
          </Link>
        )}
        {p.from_fork && <span>Its branch is in a fork: it cannot be started by hand.</span>}
        {p.source_branch && !p.from_fork && (
          <Link
            {...startLink(p.repo, { branch: p.source_branch })}
            className="btn sm"
            title={`Start a pipeline by hand on ${p.source_branch}`}
            data-testid="run-branch"
          >
            Run…
          </Link>
        )}
        <Link {...pullLink(p.repo, p.number)} className="btn sm" data-testid="open-pull">
          Open pull request <kbd>↵</kbd>
        </Link>
        {p.url && (
          <a className="btn sm quiet" href={p.url} target="_blank" rel="noopener noreferrer">
            <Icon name="ext" size={14} />
            {forgeName(p.url) ?? 'Forge'}
          </a>
        )}
      </div>
    </div>
  );
}

/** What the row has no room for: why it waits, for all of whom, all that stands in its way, and its branches. */
function Tells({ it, w, me, now }: { it: PullItem; w: PullWait; me: string | undefined; now: number }) {
  const name = useName();
  const who = w.who.map((x) => name(x.login) + (x.since ? ` ${shortAge(x.since, now)}` : '')).join(', ') || w.text;
  const says = [who, whyWait(w), reminderOf(w.p, me)].filter(Boolean).join(' · ');
  const also = elseOf(w, me, true);
  return (
    <div className="xb">
      <div data-testid="pull-why">
        Waits for <b>{w.verb}</b> · {says}
      </div>
      {also.length > 0 && (
        <div data-testid="pull-also">
          Also <b>{also.join(', ')}</b>
        </div>
      )}
      {it.source && (
        <div data-testid="pull-branch">
          Branch <span className="mono">{it.source}</span>
          {it.target && (
            <>
              {' '}
              into <span className="mono">{it.target}</span>
            </>
          )}
        </div>
      )}
    </div>
  );
}

function Stopped({ line }: { line: Extract<HeadLine, { t: 'error' }> }) {
  const ran = line.word === 'failed';
  return (
    <section>
      <h3>{ran ? 'Why it failed' : 'Why it did not run'}</h3>
      <div className="cz">
        <Glyph kind="fail" />
        <div>
          <div className="x">{line.error}</div>
          <div className="y">{ran ? 'No failed step tells more.' : 'No step ran.'}</div>
        </div>
      </div>
    </section>
  );
}

/** The heading over the failed steps: a run that did not end red is not red. */
const CAUSES_TITLE: Partial<Record<PullState, string>> = {
  failing: 'Why it is red',
  running: 'Failed so far',
  stopped: 'Failed before it stopped',
};

function Causes({ it }: { it: PullItem }) {
  const head = it.p.head!;
  const failed = head.failed_steps ?? [];
  const groups = causeGroups(failed);
  // the list tells only the first failed steps
  const of = head.steps_failed > failed.length ? `the first ${failed.length} of ${head.steps_failed}` : failed.length;
  return (
    <section>
      <h3>
        {(it.state && CAUSES_TITLE[it.state]) ?? 'Failed steps'}{' '}
        <span className="c">
          {groups.length} cause{s(groups.length)} in {of} step{s(Math.max(failed.length, head.steps_failed))}
        </span>
      </h3>
      {groups.map(({ cause, steps }, i) => {
        const first = steps[0]!;
        const kind = cause ? kindBefore(cause) : first.exit_code === undefined ? 'failed' : `exit ${first.exit_code}`;
        return (
          <div key={first.id} className={'cz' + (i === 0 ? ' first' : '')}>
            <Glyph kind={i === 0 ? 'cause' : 'fail'} />
            <div>
              <div className="x">
                {kind && <b>{kind}</b>}
                {cause ? cause.title : 'cause not found yet'}
              </div>
              {steps.map((x) => (
                <div key={x.id} className="y">
                  <Link {...runLink(it.p.repo, head.number, x.id)}>
                    {x.workflow} › {x.name}
                  </Link>
                </div>
              ))}
            </div>
          </div>
        );
      })}
    </section>
  );
}

/**
 * The checks of the head's run: with their durations and failed steps once
 * the details of that same run are read, till then as the list tells them,
 * which is the first MAX_LISTED_CHECKS (partial: there may be more). When
 * the details could not be read again (lost), the states are the list's, and
 * the details lend what they know of the checks they can be matched to.
 */
export function checksOf(it: PullItem, d: PullDetail | undefined, lost = false): { checks: Check[]; partial: boolean } {
  const head = it.p.head;
  const listed = it.p.workflows;
  const partial = listed.length >= MAX_LISTED_CHECKS;
  const run = d?.commits.flatMap((c) => c.attempts).find((a) => a.pipeline.id === head?.id);
  if (!d || !run) return { checks: listed, partial };
  if (lost) {
    const only = <T extends { name: string }>(l: readonly T[], name: string) => {
      const all = l.filter((x) => x.name === name);
      return all.length === 1 ? all[0] : undefined;
    };
    const checks = listed.map((w): Check => {
      const cell = only(listed, w.name) && only(run.workflows, w.name);
      if (!cell) return w;
      // what is told of another state is not of this one
      return kindOf(cell.status) === kindOf(w.status) ? { ...cell, status: w.status } : { ...w, pid: cell.pid };
    });
    return { checks, partial };
  }
  const at = new Map(d.rows.map((name, i) => [name, i]));
  const checks = [...run.workflows].sort((a, b) => (at.get(a.name) ?? Infinity) - (at.get(b.name) ?? Infinity));
  return { checks, partial: false };
}

/** The names of the checks; those of a matrix share one, so they are numbered. */
export function checkNames(checks: readonly { name: string }[]): string[] {
  const all = checks.map((c) => c.name);
  const seen = new Map<string, number>();
  return all.map((name) => {
    if (all.indexOf(name) === all.lastIndexOf(name)) return name;
    const n = (seen.get(name) ?? 0) + 1;
    seen.set(name, n);
    return `${name} (${n})`;
  });
}

/** Every kind a status may have: the counts add up to the checks. */
const COUNTED: Kind[] = ['fail', 'killed', 'run', 'pend', 'ok', 'skip', 'unknown'];

function Checks({ it, checks, partial }: { it: PullItem; checks: Check[]; partial: boolean }) {
  const head = it.p.head;
  const counts = COUNTED.map((k) => [k, checks.filter((c) => kindOfCell(c) === k).length] as const)
    .filter(([, n]) => n > 0)
    .map(([k, n]) => `${n} ${KIND_WORD[k]}`);
  const names = checkNames(checks);
  return (
    <section data-testid="pull-checks">
      <h3>
        Checks{' '}
        <span className="c">
          {partial && `first ${checks.length}: `}
          {counts.join(' · ')}
        </span>
      </h3>
      {checks.slice(0, MAX_CHECKS).map((c, i) => {
        const k: Kind = c.flaky ? 'flaky' : kindOfCell(c);
        const word = k === 'ok' ? '' : k === 'unknown' ? c.status : KIND_WORD[k];
        return (
          <div key={c.pid ?? 'n' + i} className="ln ch">
            <Glyph kind={k} label={word || KIND_WORD.ok} />
            <span className="nm" title={names[i]}>
              {names[i]}
            </span>
            <span title={c.failed_step_names?.join('\n')}>
              {c.failed_step?.name ?? word} <MoreFailed names={c.failed_step_names} />
            </span>
            <span className="d">{clock(c.duration_s)}</span>
          </div>
        );
      })}
      {head && checks.length > MAX_CHECKS && (
        <Link className="ln more" {...runLink(it.p.repo, head.number)}>
          {checks.length - MAX_CHECKS} more in #{head.number}
        </Link>
      )}
      {!checks.length && (
        <p className="xq">
          {it.line.t === 'error'
            ? 'None: it did not run.'
            : head
              ? 'None yet.'
              : `None on ${it.sha.slice(0, 7) || 'the head commit'} yet.`}
        </p>
      )}
    </section>
  );
}

function Runs({
  repo,
  d,
  now,
  error,
  retry,
}: {
  repo: string;
  d: PullDetail | undefined;
  now: number;
  error: string | undefined;
  retry: () => void;
}) {
  const failed = error !== undefined && (
    <p className="xq" role="alert">
      {d ? 'They could not be read again, these are as last read.' : 'They could not be read.'} {error}{' '}
      <button type="button" className="lnk" onClick={retry}>
        Try again
      </button>
    </p>
  );
  if (!d)
    return (
      <section data-testid="pull-runs">
        <h3>Runs</h3>
        {failed || <p className="xq">Loading…</p>}
      </section>
    );
  // the newest first: a commit made earlier may have the newest run, restarted
  const runs = d.commits
    .flatMap((c) => c.attempts.map((a) => ({ c, a })))
    .sort((x, y) => y.a.pipeline.number - x.a.pipeline.number);
  const commits = d.commits.filter((c) => c.attempts.length).length;
  return (
    <section data-testid="pull-runs">
      <h3>
        Runs{' '}
        {runs.length > 0 && (
          <span className="c">
            {runs.length} on {commits} commit{s(commits)}
          </span>
        )}
      </h3>
      {failed}
      {runs.slice(0, MAX_RUNS).map(({ c, a }) => {
        const run = a.pipeline;
        const k = kindOf(run.status);
        const failed = a.workflows.filter((w) => kindOf(w.status) === 'fail').length;
        const word = a.superseded
          ? 'superseded'
          : stopError(run) && !run.steps_ok && !run.steps_failed
            ? 'did not run'
            : failed
              ? `${failed} failed`
              : runWord(run.status);
        return (
          <div key={run.id} className={'ln rn' + (a.superseded ? ' old' : '')}>
            <Glyph kind={k} label={word} />
            <Link className="mono nm" {...runLink(repo, run.number)}>
              #{run.number}
            </Link>
            <span className="mono">
              {c.sha.slice(0, 7)}
              {c.attempts.length > 1 && ` · try ${a.attempt}`}
            </span>
            <span>{word}</span>
            <span className="d">{shortAge(run.finished_at ?? run.created_at, now)}</span>
          </div>
        );
      })}
      {!runs.length && <p className="xq">None yet.</p>}
    </section>
  );
}
