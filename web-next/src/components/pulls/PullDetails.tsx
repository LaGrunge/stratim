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
import { clock, kindOf, type Kind } from '../../lib/model/pipeline';
import { configError, forgeName, type PullItem } from '../../lib/model/pullList';
import { causeGroups } from '../../lib/model/pulls';
import { shortAge } from '../../lib/time';
import { Glyph, Icon } from '../glyphs';
import { causeLink, KIND_WORD, pullLink, runLink } from './links';

const MAX_RUNS = 6;
const MAX_CHECKS = 12;

type Check = Pick<WorkflowCell, 'name' | 'status'> & Partial<WorkflowCell>;

const s = (n: number) => (n === 1 ? '' : 's');

export function PullDetails({ it, now }: { it: PullItem; now: number }) {
  const { p } = it;
  const detail = useQuery(q.pull(p.repo, p.number));
  const why = it.configError ? <Stopped error={it.configError} /> : <Causes it={it} />;
  const cause = causeLink(it);
  const red = !!it.configError || !!p.head?.failed_steps?.length;
  const times = [
    p.created_at && `Opened ${shortAge(p.created_at, now)} ago`,
    p.updated_at && `updated ${shortAge(p.updated_at, now)} ago`,
    p.head?.warnings && `${p.head.warnings} config warning${s(p.head.warnings)}`,
  ];
  return (
    <div className={'xd' + (red ? '' : ' two')} data-testid="pull-details">
      {red && why}
      <Checks it={it} checks={checksOf(it, detail.data)} />
      <Runs
        repo={p.repo}
        d={detail.data}
        now={now}
        error={detail.isError ? detail.error.message : undefined}
        retry={() => void detail.refetch()}
      />
      <div className="xf">
        <span>{times.filter(Boolean).join(' · ')}</span>
        <span className="sp" />
        {cause && (
          <Link {...cause} className="btn sm" data-testid="open-cause">
            {it.configError ? 'Open the error' : 'Open first cause'} <kbd>c</kbd>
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

function Stopped({ error }: { error: string }) {
  return (
    <section>
      <h3>Why it did not run</h3>
      <div className="cz">
        <Glyph kind="fail" />
        <div>
          <div className="x">{error}</div>
          <div className="y">No step ran. A restart ends the same way: fix the config and push.</div>
        </div>
      </div>
    </section>
  );
}

function Causes({ it }: { it: PullItem }) {
  const head = it.p.head!;
  const failed = head.failed_steps ?? [];
  const groups = causeGroups(failed);
  // the list tells only the first failed steps
  const of = head.steps_failed > failed.length ? `the first ${failed.length} of ${head.steps_failed}` : failed.length;
  return (
    <section>
      <h3>
        Why it is red{' '}
        <span className="c">
          {groups.length} cause{s(groups.length)} in {of} step{s(Math.max(failed.length, head.steps_failed))}
        </span>
      </h3>
      {groups.map(({ cause, steps }, i) => {
        const first = steps[0]!;
        return (
          <div key={first.id} className={'cz' + (i === 0 ? ' first' : '')}>
            <Glyph kind={i === 0 ? 'cause' : 'fail'} />
            <div>
              <div className="x">
                <b>{cause?.kind ?? (first.exit_code === undefined ? 'failed' : `exit ${first.exit_code}`)}</b>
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
 * the details of that same run are read, till then as the list tells them.
 */
export function checksOf(it: PullItem, d: PullDetail | undefined): Check[] {
  const head = it.p.head;
  const run = d?.commits.flatMap((c) => c.attempts).find((a) => a.pipeline.id === head?.id);
  if (!d || !run) return it.p.workflows;
  const at = new Map(d.rows.map((name, i) => [name, i]));
  return [...run.workflows].sort((a, b) => (at.get(a.name) ?? Infinity) - (at.get(b.name) ?? Infinity));
}

const COUNTED: Kind[] = ['fail', 'killed', 'run', 'pend', 'ok'];

function Checks({ it, checks }: { it: PullItem; checks: Check[] }) {
  const head = it.p.head;
  const counts = COUNTED.map((k) => [k, checks.filter((c) => kindOf(c.status) === k).length] as const)
    .filter(([, n]) => n > 0)
    .map(([k, n]) => `${n} ${KIND_WORD[k]}`);
  return (
    <section data-testid="pull-checks">
      <h3>
        Checks <span className="c">{counts.join(' · ')}</span>
      </h3>
      {checks.slice(0, MAX_CHECKS).map((c) => {
        const k: Kind = c.flaky ? 'flaky' : kindOf(c.status);
        const word = k === 'ok' ? '' : k === 'unknown' ? c.status : KIND_WORD[k];
        return (
          <div key={c.name} className="ln ch">
            <Glyph kind={k} label={word || KIND_WORD.ok} />
            <span className="nm" title={c.name}>
              {c.name}
            </span>
            <span title={c.failed_step?.name}>{c.failed_step?.name ?? word}</span>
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
          {it.configError
            ? 'None: the config stopped the run.'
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
  if (!d)
    return (
      <section data-testid="pull-runs">
        <h3>Runs</h3>
        {error === undefined ? (
          <p className="xq">Loading…</p>
        ) : (
          <p className="xq" role="alert">
            They could not be read. {error}{' '}
            <button type="button" className="lnk" onClick={retry}>
              Try again
            </button>
          </p>
        )}
      </section>
    );
  const runs = d.commits.flatMap((c) => c.attempts.map((a) => ({ c, a }))).reverse();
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
      {runs.slice(0, MAX_RUNS).map(({ c, a }) => {
        const run = a.pipeline;
        const k = kindOf(run.status);
        const failed = a.workflows.filter((w) => kindOf(w.status) === 'fail').length;
        const word = a.superseded
          ? 'superseded'
          : configError(run)
            ? 'config error'
            : failed
              ? `${failed} failed`
              : k === 'unknown'
                ? run.status
                : KIND_WORD[k];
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
