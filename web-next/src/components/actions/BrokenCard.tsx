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

// The default branch or the cron that the user broke: before all else, as
// others wait for it. One red run may be a flake: it is run again first.
import { Link } from '@tanstack/react-router';
import { count } from '../../lib/format';
import { runLink } from '../../lib/links';
import { standOf } from '../../lib/model/heads';
import { kindBefore } from '../../lib/model/firstCause';
import { kindOf } from '../../lib/model/kind';
import type { Again, Broken } from '../../lib/model/mine';
import { shortAge } from '../../lib/time';
import { Glyph } from '../glyphs';
import { Strip } from '../heads/Strip';
import { openRow } from '../PullTitle';
import { RepoName, RepoTag } from '../RepoTag';
import { Button, Told } from './Button';
import { titleId } from './Row';
import { useAgain, type OnRestart, type RowAction } from './useRestarts';

export const brokenKey = ({ repo, name, h }: Broken) => `head-${repo}/${h?.kind ?? 'branch'}/${name}`;

/** The newest red run, whose failed steps the row has. */
const redRun = ({ h }: Broken) => h?.runs.findLast((r) => kindOf(r.status) === 'fail') ?? h?.break?.red_since;

/** Whether it failed once and nothing runs now: then it is run again. */
export function flakeOf(b: Broken, now: number): Again | undefined {
  const run = redRun(b);
  if (!b.h || !run || standOf(b.h, now) !== 'once' || b.h.state === 'running') return undefined;
  return { key: brokenKey(b), repo: b.repo, id: run.id, failedOnly: true };
}

export function fixLink(b: Broken) {
  const run = redRun(b);
  return run && runLink(b.repo, run.number, b.h!.failed_steps[0]?.id);
}

export function BrokenCard({
  b,
  names,
  now,
  selected,
  theirs,
  action: acted,
  onRestart,
}: {
  b: Broken;
  /** of the repositories whose tag is another's too */
  names: ReadonlyMap<string, string>;
  now: number;
  selected: boolean;
  /** of another: told, not offered */
  theirs: boolean;
  action: RowAction | undefined;
  onRestart: OnRestart;
}) {
  const { h, repo, name, blocked } = b;
  const key = brokenKey(b);
  const by = titleId(key);
  const once = !!h && standOf(h, now) === 'once';
  const again = flakeOf(b, now);
  const { action, lost, told } = useAgain(acted, redRun(b)?.id, again, true);
  const since = h?.break?.red_since;
  const step = h?.failed_steps[0];
  const kind = step?.cause && kindBefore(step.cause);
  const tone = once ? 'warn' : 'bad';
  const link = fixLink(b);
  const does = again
    ? { t: 'restart' as const, label: 'Rerun', again }
    : link && {
        t: 'link' as const,
        is: 'cause' as const,
        label: h?.kind === 'cron' ? 'Fix the cron' : 'Fix the base',
        to: link,
      };
  const newest = h?.state === 'running' ? h.runs.at(-1) : undefined;
  return (
    <section
      className={`broke mv-${tone}${selected ? ' sel' : ''}`}
      aria-labelledby={by}
      data-pull={key}
      data-testid="broken"
      aria-current={selected ? 'true' : undefined}
      onClick={openRow}
    >
      {theirs ? (
        <Told tone={tone}>{does?.label ?? 'Fix the base'}</Told>
      ) : does ? (
        <Button
          does={does}
          tone={tone}
          by={by}
          repo={repo}
          again={again}
          action={action}
          lost={lost}
          onRestart={onRestart}
        />
      ) : (
        <Link to="/main" className="btn sm mv mv-bad solid" aria-describedby={by}>
          Fix the base
        </Link>
      )}
      <Glyph kind="fail" size={16} />
      <div className="t">
        <div className="a">
          <RepoTag repo={repo} />
          <Link to="/main" className="tt" id={by}>
            {name} {!since ? 'is red' : once ? `failed once at #${since.number}` : `is red since #${since.number}`}
            <span className="vh"> in {repo}</span>
          </Link>
          {since && (
            <span className="i2 by">
              {once ? 'may be a flake' : `${theirs ? 'they' : 'you'} pushed last`}
              {since.finished_at && ` · ${shortAge(since.finished_at, now)}`}
            </span>
          )}
        </div>
        {told ? (
          <div className="s told" role="alert">
            {told}
          </div>
        ) : (
          (step || names.has(repo)) && (
            <div className="s" title={step && `${step.workflow} › ${step.name}`}>
              <RepoName repo={repo} names={names} />
              {step && (
                <>
                  <Glyph kind="cause" size={11} />
                  {kind && <b className="cl">{kind}</b>}
                  {!step.cause && <b className="cl">{step.name}</b>}
                  <span className="why">{step.cause?.title ?? 'cause not known yet'}</span>
                </>
              )}
            </div>
          )
        )}
      </div>
      <div className="x">
        {h && <Strip runs={h.runs} repo={repo} last={10} height={22} bar={8} />}
        <span className="i2">
          {[
            newest && `#${newest.number} runs`,
            blocked > 0 && `${count(blocked, 'PR')} ${blocked > 1 ? 'wait' : 'waits'} for it`,
          ]
            .filter(Boolean)
            .join(' · ')}
        </span>
      </div>
    </section>
  );
}
