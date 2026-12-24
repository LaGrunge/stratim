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

// How a red branch or cron is broken, under its row on Main: who repairs it, and
// on demand the failed steps and the pushes that may have broken it.
import { useState } from 'react';
import { Link } from '@tanstack/react-router';
import type { BreakSuspect, HeadView, Step } from '../../lib/api/types';
import { pullLink, runLink } from '../../lib/links';
import { kindOf } from '../../lib/model/kind';
import { sinceGreen } from '../../lib/model/headList';
import { shortAge, shortAgo } from '../../lib/time';
import { Avatar } from '../avatar';
import { Glyph, Icon } from '../glyphs';

/** Of each list so many are shown at first: the rest on demand. */
const FIRST_STEPS = 3;
const FIRST_SUSPECTS = 5;

const causeOf = (s: Step) => s.cause?.title ?? `exit ${s.exit_code ?? '?'}, cause not known yet`;

/** Rows of a list, the first of them until more are asked for. */
function useFirst<T>(all: readonly T[], first: number) {
  const [whole, setWhole] = useState(false);
  // one more is not worth a button
  const cut = all.length > first + 1;
  return {
    shown: cut && !whole ? all.slice(0, first) : all,
    more: cut && (
      <button type="button" className="lnk" aria-expanded={whole} onClick={() => setWhole(!whole)}>
        {whole ? 'Show fewer' : `Show ${all.length - first} more`}
      </button>
    ),
  };
}

export function Incident({
  h,
  now,
  open,
  id,
  onToggle,
}: {
  h: HeadView;
  now: number;
  open: boolean;
  /** of the details */
  id: string;
  onToggle: () => void;
}) {
  const b = h.break!;
  const first = h.failed_steps[0];
  // the failed steps are of the newest red run
  const red = h.runs.findLast((r) => kindOf(r.status) === 'fail')?.number ?? b.red_since.number;
  return (
    <>
      <div className="own">
        <span className="who">
          {b.owner && <Avatar login={b.owner} size={24} />}
          {b.owner ? (
            <span>
              <b>{b.owner}</b> repairs it
            </span>
          ) : (
            <span>Nobody is known to repair it</span>
          )}
        </span>
        <span className="facts">
          {b.last_green && open ? (
            <>
              {b.owner && 'pushed last · '}last green{' '}
              <Link {...runLink(h.repo, b.last_green.number)}>#{b.last_green.number}</Link>
              {b.last_green.finished_at && `, ${shortAgo(b.last_green.finished_at, now)}`}
            </>
          ) : (
            sinceGreen(b)
          )}
        </span>
        {!open && first && (
          <span className="one">
            <Glyph kind="cause" size={13} />
            <span className="mono path">
              {first.workflow} › {first.name}
            </span>
            <span className="why">
              <b>{first.cause?.kind ?? 'failed'}</b>
              {causeOf(first)}
            </span>
          </span>
        )}
        {open && b.compare_url && (
          <a className="lnk cmp" href={b.compare_url} target="_blank" rel="noreferrer">
            Compare with last green
          </a>
        )}
        <button
          type="button"
          className="btn icon xp"
          aria-expanded={open}
          aria-controls={open ? id : undefined}
          aria-label={`Details of ${h.name}`}
          title={open ? 'Fewer details (e)' : 'More details (e)'}
          onClick={onToggle}
        >
          <Icon name="chev-d" size={14} />
        </button>
      </div>
      {open && <Details h={h} id={id} now={now} red={red} />}
    </>
  );
}

function Details({ h, id, now, red }: { h: HeadView; id: string; now: number; red: number }) {
  const b = h.break!;
  const all = h.failed_steps;
  const steps = useFirst(all, FIRST_STEPS);
  const suspects = useFirst(b.suspects, FIRST_SUSPECTS);
  const total = h.failed_steps_total;
  const workflows = new Set(all.map((s) => s.workflow)).size;
  return (
    <div className="det" id={id} role="group" aria-label={`Details of ${h.name}`}>
      <section>
        <h3>
          Failed steps{' '}
          <span className="c">
            {total}
            {total === all.length && ` in ${workflows} workflow${workflows === 1 ? '' : 's'}`} · #{red}
          </span>
        </h3>
        <ul>
          {steps.shown.map((s) => (
            <li key={s.id} className="f">
              <Glyph kind="cause" size={13} />
              <Link {...runLink(h.repo, red, s.id)} className="mono path" title={`${s.workflow} › ${s.name}`}>
                {s.workflow} › {s.name}
              </Link>
              <span className="why">
                <b>{s.cause?.kind ?? 'failed'}</b>
                {causeOf(s)}
              </span>
            </li>
          ))}
        </ul>
        {steps.more}
        {total > all.length && (
          <Link className="lnk" {...runLink(h.repo, red)}>
            All {total} in #{red}
          </Link>
        )}
      </section>
      <section>
        <h3>
          Pushed {b.last_green && `after #${b.last_green.number}, `}before #{b.red_since.number}{' '}
          {b.suspects_total > 0 && (
            <span className="c">
              {b.suspects_total > b.suspects.length ? `${b.suspects.length} of ${b.suspects_total}` : b.suspects_total}
            </span>
          )}
        </h3>
        {b.suspects.length ? (
          <ul>
            {suspects.shown.map((s) => (
              <Suspect key={s.pipeline_id} s={s} repo={h.repo} now={now} />
            ))}
          </ul>
        ) : (
          <p>{b.last_green ? 'Nothing: ' + sinceGreen(b) + '.' : 'Not known: no green run is known.'}</p>
        )}
        {suspects.more}
      </section>
    </div>
  );
}

function Suspect({ s, repo, now }: { s: BreakSuspect; repo: string; now: number }) {
  const title = s.title || s.commit.slice(0, 7);
  return (
    <li className="q">
      {s.author ? <Avatar login={s.author} size={24} /> : <i />}
      {s.pull_request ? (
        <Link {...pullLink(repo, s.pull_request)} className="tt" title={title}>
          {title}
        </Link>
      ) : (
        <Link {...runLink(repo, s.number)} className="tt" title={title}>
          {title}
        </Link>
      )}
      <Sha sha={s.commit} url={s.commit_url} />
      <span className="by">{[s.author, s.pull_request && `PR #${s.pull_request}`].filter(Boolean).join(' · ')}</span>
      <span className="n mono">
        #{s.number}
        {s.created_at && ` · ${shortAge(s.created_at, now)}`}
      </span>
    </li>
  );
}

/** A commit, short, and its page on the forge when there is one. */
export const Sha = ({ sha, url }: { sha: string; url?: string }) =>
  url ? (
    <a className="mono sha" href={url} target="_blank" rel="noreferrer" title={sha}>
      {sha.slice(0, 7)}
    </a>
  ) : (
    <span className="mono sha" title={sha}>
      {sha.slice(0, 7)}
    </span>
  );
