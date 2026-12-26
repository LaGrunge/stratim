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

// The move of a row of Actions: a button that does it, or a link to where it is done.
import type { ReactNode } from 'react';
import { Link } from '@tanstack/react-router';
import type { Lost } from '../../lib/api/restart';
import { runLink } from '../../lib/links';
import type { Again, Do } from '../../lib/model/mine';
import type { MoveTone } from '../../lib/model/moves';
import { Icon } from '../glyphs';
import type { OnRestart, RowAction } from './useRestarts';

const TEST = { cause: 'open-cause', error: 'open-error', run: 'run-ci', pull: undefined };

/** The move of another, in words. */
export const Told = ({ tone, children }: { tone: MoveTone; children: ReactNode }) => (
  <span className={'mvt mv-' + tone}>
    <i aria-hidden="true" />
    {children}
  </span>
);

export function Button({
  does,
  tone,
  by,
  repo,
  again,
  action,
  lost,
  onRestart,
  title,
}: {
  does: Do;
  tone: MoveTone;
  /** the id of what it is of */
  by: string;
  repo: string;
  again: Again | undefined;
  action: RowAction | undefined;
  /** the last restart got no answer */
  lost: Lost | undefined;
  onRestart: OnRestart;
  title?: string;
}) {
  const move = { className: 'btn sm mv mv-' + tone, 'aria-describedby': by };
  if (action?.t === 'busy')
    return (
      <span className="who" aria-live="polite">
        Restarting…
      </span>
    );
  if (action?.t === 'done')
    return (
      <Link {...move} {...runLink(repo, action.number)} data-testid="restarted">
        Restarted: #{action.number}
      </Link>
    );
  if (action?.t === 'error') return <span className="who err">Not restarted</span>;
  if (again && (lost || does.t === 'restart'))
    return (
      <button
        type="button"
        {...move}
        onClick={() => onRestart(again)}
        data-testid={lost ? 'restart-again' : 'restart-failed'}
      >
        <Icon name="restart" size={14} />
        {lost?.again
          ? 'Press again'
          : !lost && does.t === 'restart'
            ? does.label
            : again.failedOnly
              ? 'Restart from failed'
              : 'Full restart'}
      </button>
    );
  if (does.t === 'link')
    return (
      <Link
        {...move}
        className={move.className + (does.is === 'cause' || does.is === 'error' ? ' solid' : '')}
        {...does.to}
        data-testid={TEST[does.is]}
      >
        {does.label}
      </Link>
    );
  return (
    <a
      {...move}
      href={does.t === 'forge' ? does.href : undefined}
      target="_blank"
      rel="noreferrer"
      title={title}
      data-testid="on-forge"
    >
      {does.label}
      <Icon name="ext" size={12} />
      <span className="vh"> on the forge</span>
    </a>
  );
}
