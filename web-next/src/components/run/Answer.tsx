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

// What a start now would do, told before it: the workflows that run, those
// left out and why, what it cancels, or why nothing can start.
import type { ReactNode, Ref } from 'react';
import { Link } from '@tanstack/react-router';
import type { RunPreview } from '../../lib/api/types';
import { runLink } from '../../lib/links';
import { count, errorsOf, fileUrl, leftOut, pickedFault, running, verdict } from '../../lib/model/run';
import { hiddenErrors } from '../../lib/model/pipelineErrors';
import { reasonOf } from '../../lib/reason';
import { Icon } from '../glyphs';

/** What a form does with the pipeline: it starts one, or saves a cron that will. */
const WORDS = {
  hand: { still: 'You can start it all the same', then: 'the files are read then', runs: 'as it is asked for now' },
  cron: { still: 'It can be saved all the same', then: 'the files are read at each run', runs: 'on this cron' },
};
type Of = keyof typeof WORDS;

export interface StartFault {
  title: string;
  /** the title in the bar */
  short: string;
  why: string;
  /** the pipelines of this branch may have the one it is about */
  branch?: string;
}

/** An answer that takes longer than this is told to: how long, in seconds. */
const SLOW_S = 3;

/** Errors shown: the rest are counted. */
const MAX_ERRORS = 5;

export function Answer({
  boxRef,
  repo,
  forge,
  p,
  error,
  noBranch,
  waited,
  old,
  refused,
  busy,
  marked,
  started,
  of = 'hand',
  folds = false,
  onRead,
  onAnother,
}: {
  boxRef: Ref<HTMLElement>;
  repo: string;
  forge: string;
  p: RunPreview | undefined;
  error: Error | null;
  /** the branch asked for is not there */
  noBranch: boolean;
  /** seconds the answer to the form as it is now has been waited for */
  waited: number;
  /** what is told is of the form as it was before */
  old: boolean;
  /** a start would be refused for the same reason */
  refused: boolean;
  /** it is read again */
  busy: boolean;
  /** a field of the form is marked as wrong: what the server says is of it */
  marked: boolean;
  /** why the start failed */
  started: StartFault | undefined;
  of?: Of;
  /** those left out are told when they are asked for */
  folds?: boolean;
  onRead: () => void;
  /** starts one more than the one the answer to which was lost */
  onAnother?: () => void;
}) {
  const again = (
    <button type="button" className="btn" aria-busy={busy} onClick={onRead} data-testid="run-read">
      {busy ? 'Reading…' : 'Read again'}
    </button>
  );
  const long = `, ${waited} s so far. ${WORDS[of].still}.`;
  return (
    <section className="ans" ref={boxRef} tabIndex={-1} aria-label="What will start" data-testid="run-answer">
      {started && (
        <div className="er" role="alert" data-testid="run-error">
          <b>{started.title}</b>
          <span>{started.why}</span>
          {started.branch && (
            <>
              {' '}
              See the{' '}
              <Link className="lnk" to="/pipelines" search={{ repo: [repo], branch: started.branch }}>
                pipelines of {started.branch}
              </Link>{' '}
              first.
            </>
          )}
          {onAnother && (
            <>
              {' '}
              <button type="button" className="lnk" onClick={onAnother} data-testid="run-another">
                Start another
              </button>
            </>
          )}
        </div>
      )}
      {noBranch ? (
        <p>Choose a branch of the repository: what will start is told then.</p>
      ) : error && !p ? (
        <Unanswered error={error} refused={refused} of={of}>
          {again}
        </Unanswered>
      ) : !p ? (
        <>
          <h2>It will start</h2>
          <p>
            Reading the files on {forge}
            {waited >= SLOW_S ? long : '.'}
          </p>
          <div className="sk" aria-hidden="true">
            <i style={{ width: '52%' }} />
            <i style={{ width: '38%' }} />
            <i style={{ width: '61%' }} />
          </div>
        </>
      ) : (
        <>
          {old && waited >= SLOW_S && (
            <p className="rd">
              Reading what would start now
              {long}
            </p>
          )}
          <div className={old ? 'old' : undefined} aria-busy={busy}>
            {error && <p className="bad">It could not be read again. {reasonOf(error)}</p>}
            <Told p={p} repo={repo} marked={marked} of={of} folds={folds}>
              {again}
            </Told>
          </div>
        </>
      )}
    </section>
  );
}

/** Not an error of the files: they were not read, and a start may work, unless it is refused too. */
function Unanswered({ error, refused, of, children }: { error: Error; refused: boolean; of: Of; children: ReactNode }) {
  return (
    <div role="alert">
      <h2>{refused ? 'It cannot be started now' : 'What would start could not be read'}</h2>
      <p>
        {reasonOf(error) + ' '}
        {!refused && `So it is not known what would start. ${WORDS[of].still}: ${WORDS[of].then}.`}
      </p>
      <div className="acts">{children}</div>
    </div>
  );
}

function Told({
  p,
  repo,
  marked,
  of,
  folds,
  children,
}: {
  p: RunPreview;
  repo: string;
  marked: boolean;
  of: Of;
  folds: boolean;
  children: ReactNode;
}) {
  switch (verdict(p)) {
    case 'starts':
      return (
        <>
          <h2>It will start {count(running(p).length)}</h2>
          <Cancels p={p} repo={repo} />
          <ul className="wfs">
            {running(p).map((w) => (
              <li key={w.name}>
                <b>{w.name}</b>
                <span>
                  {[(w.count ?? 1) > 1 && `${w.count} at once`, w.after?.length && `after ${w.after.join(', ')}`]
                    .filter(Boolean)
                    .join(', ')}
                </span>
              </li>
            ))}
          </ul>
          <Left p={p} title="Left out" folds={folds} />
        </>
      );
    case 'no_config':
      return (
        <>
          <div className="er" role="alert">
            <b>It would start nothing</b>
            <span>There are no pipeline files on {p.branch}.</span>
          </div>
          <div className="acts">{children}</div>
        </>
      );
    case 'errors':
      if (marked)
        return (
          <>
            <h2>A field has to be changed</h2>
            <p>It is marked, with the reason beside it. What will start is told then.</p>
          </>
        );
      return <Errors p={p}>{children}</Errors>;
    case 'nothing': {
      const fault = pickedFault(p);
      const hint = !fault && p.workflows.some((w) => w.why?.kind === 'event');
      return (
        <>
          <div className="er" role="alert">
            <b>It would start nothing</b>
            <span>
              {fault ??
                (p.workflows.length === 1
                  ? `The workflow of ${p.branch} does not run ${WORDS[of].runs}.`
                  : `None of the ${p.workflows.length} workflows of ${p.branch} runs ${WORDS[of].runs}.`)}
            </span>
          </div>
          <Left p={p} title={fault ? 'Left out' : 'Why'} />
          {hint && of === 'hand' && (
            <p className="hp">
              A workflow runs by hand with <code>event: manual</code> in its <code>when</code>.
            </p>
          )}
          {hint && of === 'cron' && (
            <p className="hp">
              Pick one of them under What to run: it then runs whatever its <code>when</code> says. Or add{' '}
              <code>event: cron</code> to that.
            </p>
          )}
          <div className="acts">{children}</div>
        </>
      );
    }
  }
}

function Errors({ p, children }: { p: RunPreview; children: ReactNode }) {
  const errors = errorsOf(p);
  const first = errors.map((e) => fileUrl(p, e.file)).find(Boolean);
  const more = errors.length - MAX_ERRORS + hiddenErrors(p).errors;
  return (
    <>
      <div className="er" role="alert">
        <b>It cannot start as it is</b>
        {errors.slice(0, MAX_ERRORS).map((e, i) => (
          <div key={i} className="e">
            {e.file && <span className="mono">{e.file}</span>}
            <code>{e.message}</code>
          </div>
        ))}
        {more > 0 && <span>and {more} more</span>}
      </div>
      <p className="hp">Repair it on {p.branch}, then read it again.</p>
      <div className="acts">
        {first && (
          <a className="btn" href={first} target="_blank" rel="noopener noreferrer">
            Open the file <Icon name="ext" size={13} />
          </a>
        )}
        {children}
      </div>
    </>
  );
}

function Cancels({ p, repo }: { p: RunPreview; repo: string }) {
  if (!p.cancels?.length) return null;
  return (
    <p className="cnl" data-testid="run-cancels">
      It will cancel{' '}
      {p.cancels.map((n, i) => (
        <span key={n}>
          {i > 0 && ', '}
          <Link className="lnk" {...runLink(repo, n)}>
            #{n}
          </Link>
        </span>
      ))}
      , started by hand on {p.branch} before it.
    </p>
  );
}

function Left({ p, title, folds = false }: { p: RunPreview; title: string; folds?: boolean }) {
  const out = leftOut(p);
  if (!out.length) return null;
  const all = (
    <>
      {out.map((w) => (
        <p key={w.names[0]}>
          <b>{w.names.join(', ')}</b>
          <span>
            {w.text} {w.code && <code>{w.code}</code>}
          </span>
        </p>
      ))}
    </>
  );
  if (folds)
    return (
      <details className="lo">
        <summary>{out.reduce((n, w) => n + w.names.length, 0)} left out</summary>
        {all}
      </details>
    );
  return (
    <div className="lo">
      <h3>{title}</h3>
      {all}
    </div>
  );
}
