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

// The head of the page of a cron: its name, what may be done with it, and what
// keeps all crons of the repository from running.
import { useEffect, useRef, type ReactNode } from 'react';
import { Link } from '@tanstack/react-router';
import type { CronProblem, CronView } from '../../lib/api/types';
import { cronLink, newCronLink, runLink } from '../../lib/links';
import type { Met } from '../../lib/model/cronForm';
import { repoSettingsLink } from '../../lib/settingsLinks';
import { sentence } from '../../lib/model/crons';
import { useSecondClick } from '../../lib/secondClick';
import type { useCronDo } from './useCronDo';
import { Item, Menu } from '../crons/CronMenu';

type Do = ReturnType<typeof useCronDo>;

export function CronHead({
  repo,
  cron,
  does,
  asks,
  unsaved = false,
  onAsk,
}: {
  repo: string;
  cron: CronView;
  does: Do;
  /** it is asked whether to delete it */
  asks: boolean;
  /** the form has changes: what is done here is done with the cron as it was saved */
  unsaved?: boolean;
  onAsk: (asks: boolean) => void;
}) {
  const { act, busy, error, lost, started, unsay } = does;
  const menu = useRef<HTMLButtonElement>(null);
  const no = useRef<HTMLButtonElement>(null);
  useSecondClick(asks);
  useEffect(() => {
    if (asks) no.current?.focus();
  }, [asks]);
  const keep = () => {
    if (busy) return;
    onAsk(false);
    menu.current?.focus();
  };
  return (
    <>
      <div className="head">
        <h1>{cron.name}</h1>
        {!cron.managed && (
          <Menu name={cron.name} busy={!!busy} button={menu}>
            {(close) => (
              <>
                <Item onClick={close(() => void act('run'))}>Run now{unsaved && ' as saved'}</Item>
                <Item onClick={close(() => void act(cron.enabled ? 'turn off' : 'turn on'))}>
                  {cron.enabled ? 'Turn off' : 'Turn on'}
                </Item>
                <Link role="menuitem" className="pop-i" {...newCronLink(repo, cron.id)} onClick={close()}>
                  <span className="pop-t">Copy{unsaved && ' as saved'}</span>
                </Link>
                <div className="pop-sep" role="separator" />
                <Item bad onClick={close(() => onAsk(true))}>
                  Delete…
                </Item>
              </>
            )}
          </Menu>
        )}
      </div>
      <p className="hp" role="status">
        {!cron.managed && 'Made here.'} {!cron.enabled && <b>It is off: it starts nothing.</b>}
      </p>
      {asks && (
        <div
          className="top"
          role="group"
          aria-label={`Delete ${cron.name}?`}
          data-testid="delete-cron"
          onKeyDown={(e) => {
            if (e.key !== 'Escape') return;
            e.preventDefault();
            keep();
          }}
        >
          <div>
            <b>Delete {cron.name}?</b> It starts no more pipelines. Those it started stay.
          </div>
          <div className="acts">
            <button type="button" className="btn" ref={no} aria-disabled={!!busy} onClick={keep}>
              Keep
            </button>
            <button type="button" className="btn bad" aria-disabled={!!busy} onClick={() => void act('delete')}>
              {busy === 'delete' ? 'Deleting…' : 'Delete'}
            </button>
          </div>
        </div>
      )}
      {started !== undefined && (
        <div className="top" role="status" data-testid="cron-started">
          <div>
            It started as{' '}
            <Link className="lnk" {...runLink(repo, started)}>
              #{started}
            </Link>
            , as it was saved: without what you changed here.
          </div>
          <div className="acts">
            <button type="button" className="btn" onClick={unsay}>
              Close
            </button>
          </div>
        </div>
      )}
      {error && (
        <div className="top bad" role="alert" data-testid="cron-error">
          <div>{error}</div>
          <div className="acts">
            {lost && (
              <Link className="btn" {...cronLink(repo, cron.name)}>
                See its runs
              </Link>
            )}
            <button type="button" className="btn" onClick={unsay}>
              Close
            </button>
          </div>
        </div>
      )}
    </>
  );
}

/** It is no more there: what was typed can be made a cron again. */
export function GoneHead({
  cron,
  hidden,
  busy,
  onMake,
}: {
  cron: CronView;
  /** its variables have values that were not told */
  hidden: boolean;
  busy: boolean;
  onMake: () => void;
}) {
  return (
    <>
      <div className="head">
        <h1>{cron.name}</h1>
      </div>
      <div className="top warn" role="alert" data-testid="cron-deleted">
        <div>
          <b>Somebody has deleted {cron.name}</b>
          <span>
            What you have here is kept, and can be made anew.
            {hidden && ` Without its variables ${cron.variable_names!.join(', ')}: their values were not told to you.`}
          </span>
        </div>
        <div className="acts">
          <button type="button" className="btn" aria-disabled={busy || undefined} onClick={onMake}>
            Make it anew
          </button>
        </div>
      </div>
    </>
  );
}

/** What somebody else changed while the form was open; of what was changed here too, one is chosen. */
export function Meanwhile({ met, onTake }: { met: readonly Met[]; onTake: (key: string) => void }) {
  if (!met.length) return null;
  return (
    <div className="top warn met" role="status" data-testid="cron-met">
      <div>
        <b>Changed meanwhile by somebody else</b>
        {met.map((m) => (
          <div key={m.key} className="m">
            <span>
              {m.label}: <Mono>{m.now || 'empty'}</Mono>
              {m.mine !== undefined && (
                <>
                  . You have <Mono>{m.mine || 'empty'}</Mono>
                </>
              )}
            </span>
            {m.mine !== undefined && (
              <button type="button" className="btn sm" onClick={() => onTake(m.key)}>
                Take theirs<span className="vh"> for {m.label}</span>
              </button>
            )}
          </div>
        ))}
      </div>
    </div>
  );
}

/** The page is to be left with something unsaved. */
export function Leaving({ onStay, onLeave }: { onStay: () => void; onLeave: () => void }) {
  const stay = useRef<HTMLButtonElement>(null);
  useSecondClick();
  useEffect(() => stay.current?.focus(), []);
  return (
    <div
      className="top"
      role="group"
      aria-label="Leave without saving?"
      data-testid="cron-leaving"
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.preventDefault();
        onStay();
      }}
    >
      <div>
        <b>Leave without saving?</b> What you changed here is lost.
      </div>
      <div className="acts">
        <button type="button" className="btn" ref={stay} onClick={onStay}>
          Stay
        </button>
        <button type="button" className="btn bad" onClick={onLeave}>
          Leave
        </button>
      </div>
    </div>
  );
}

/** Nothing of the cron is wrong: it can be set up, and starts once this is repaired. */
export function RepoProblem({ repo, problem, off }: { repo: string; problem: CronProblem; off: boolean }) {
  return (
    <div className="top warn" role="alert" data-testid="cron-repo">
      <div>
        <b>{off ? 'The repository is turned off' : 'No cron of this repository can start now'}</b>
        <span>
          {off ? 'None of its crons runs until it is turned on.' : sentence(problem.message)}
          {' This one can be set up all the same.'}
        </span>
      </div>
      <div className="acts">
        <Link className="btn" {...repoSettingsLink(repo, 'repository')}>
          Its settings
        </Link>
      </div>
    </div>
  );
}

/** A name of the files, or a text of them. */
export const Mono = ({ children }: { children: ReactNode }) => <span className="mono">{children}</span>;
