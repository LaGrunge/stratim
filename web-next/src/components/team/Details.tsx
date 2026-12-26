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

// What a person opens into: the pull requests that are theirs to move, and
// those of theirs that wait for others, each with why.
import { Link } from '@tanstack/react-router';
import { useId, type ReactNode } from 'react';
import type { PullView } from '../../lib/api/types';
import {
  nobodyWhy,
  oldest,
  personKey,
  whyOf,
  type Mark,
  type Move,
  type Person,
  type Wait,
  tasksOf,
} from '../../lib/model/team';
import { linesOf, MANY } from '../../lib/model/teamRows';
import { Glyph, Icon } from '../glyphs';
import { pullLink } from '../../lib/links';
import { Names, useTold } from '../Names';
import { Cause, OfMove, owing, why } from '../OfMove';
import { openRow, PullTitle } from '../PullTitle';
import { RepoTag } from '../RepoTag';
import { Age, BOTS, useLate, type ViewProps } from './parts';
import './Details.css';

function Line({
  id,
  sel,
  p,
  verb,
  age,
  children,
}: {
  id: string;
  sel: string | undefined;
  p: PullView;
  verb?: Pick<Move, 'verb' | 'tone'>;
  /** since when it is so, if that is known */
  age?: { since: string | undefined; mark: Mark };
  children: ReactNode;
}) {
  const at = useId();
  return (
    <div
      role="listitem"
      className={'ln' + (verb ? '' : ' w') + (sel === id ? ' sel' : '')}
      data-line={id}
      onClick={openRow}
    >
      {verb && (
        <span id={at + 'v'} className={'vb mv-' + verb.tone}>
          <i className="sq" />
          {verb.verb}
        </span>
      )}
      <span className="m">
        <span className="a">
          <span id={at + 'n'} className="id">
            <RepoTag repo={p.repo} />#{p.number}
          </span>
          <PullTitle p={p} to={pullLink(p.repo, p.number)} by={`${verb ? at + 'v ' : ''}${at}n ${at}s ${at}a`} />
          {p.draft && <span className="df">draft</span>}
        </span>
        <span id={at + 's'} className="s">
          {children}
        </span>
      </span>
      {age && <Age id={at + 'a'} {...age} />}
    </div>
  );
}

function OfWaits({ waits }: { waits: Wait[] }) {
  const { p, kind } = waits[0]!;
  const tasks = tasksOf(waits);
  if (tasks.length)
    return tasks.map(({ to, who }) => (
      <span key={to} className="job">
        <Names logins={who.map((x) => x.login)} />
        {why(to)}
      </span>
    ));
  if (kind === 'ci')
    return p.bucket === 'running' ? (
      <>
        <Glyph kind="run" size={11} />
        CI is running
      </>
    ) : (
      why('the forge has yet to tell whether it can be merged')
    );
  if (kind === 'admin') return why('an admin of the repository, to approve the run');
  if (kind === 'nobody') return why(nobodyWhy(p));
  if (kind === 'unread') return why(p.group ? 'its reviews are not read yet' : 'not known yet');
  // not parked for good: its author is asked about it after two weeks
  return why(
    p.group === 'dnm' ? 'its title says not to merge it' : 'nothing CI knows of: its reviews are not told here',
  );
}

type Shown = Pick<ViewProps, 'sel' | 'whole' | 'onWhole'>;

function Rest({ of, whole, onWhole }: { of: number } & Omit<Shown, 'sel'>) {
  if (whole || of <= MANY) return null;
  return (
    <button type="button" className="lnk rest" onClick={(e) => onWhole(e.currentTarget)}>
      Show all {of}
    </button>
  );
}

export function Details({ p, sel, whole, onWhole, unread }: { p: Person; unread: boolean } & Shown) {
  const { me } = useTold();
  const late = useLate();
  const mine = !!me && p.key === personKey(me);
  const [moves, waits] = linesOf(p);
  const most = whole ? undefined : MANY;
  return (
    <div className="dt">
      <section>
        <h3>{mine ? 'Your move' : 'Their move'}</h3>
        <div role="list">
          {moves!.slice(0, most).map(({ key, m }) => (
            <Line key={key} id={key} sel={sel} p={m!.p} verb={m} age={{ since: m!.since, mark: late.of(m!) }}>
              <OfMove m={m!} who={p} />
            </Line>
          ))}
        </div>
        <Rest of={moves!.length} whole={whole} onWhole={onWhole} />
        {!moves!.length && (
          <p className="q">{unread ? 'Nothing that is known: the reviews are not read yet.' : 'Nothing right now.'}</p>
        )}
      </section>
      <section>
        <h3>{mine ? 'You wait for' : 'They wait for'}</h3>
        <div role="list">
          {waits!.slice(0, most).map(({ key, ws }) => {
            const w = oldest(ws!, late.is);
            const known = w.kind !== 'unread' && w.kind !== 'rest';
            return (
              <Line key={key} id={key} sel={sel} p={w.p} age={known ? { since: w.since, mark: late.of(w) } : undefined}>
                <OfWaits waits={ws!} />
              </Line>
            );
          })}
        </div>
        <Rest of={waits!.length} whole={whole} onWhole={onWhole} />
        {!waits!.length && <p className="q">Nobody.</p>}
      </section>
      <footer>
        <Link to="/" search={mine ? {} : { as: p.login }} className="lnk">
          {mine ? 'Your queue' : `Queue of ${p.login}`}
        </Link>
        <Icon name="chev-r" size={13} />
        {p.pulls.length > 0 && (
          <>
            <Link to="/pulls" search={{ author: p.pulls[0]!.author }} className="lnk">
              {mine ? 'Your pull requests' : `Pull requests of ${p.login}`}
            </Link>
            <Icon name="chev-r" size={13} />
          </>
        )}
      </footer>
    </div>
  );
}

/** The pull requests of bots, or those nobody will move. */
export function PullsDetails({ of, pulls, sel, whole, onWhole }: { of: string; pulls: readonly PullView[] } & Shown) {
  const late = useLate();
  return (
    <div className="dt one">
      <section>
        <div role="list">
          {linesOf(of, pulls)[0]!
            .slice(0, whole ? undefined : MANY)
            .map(({ key, p }) => {
              const { m, mark } = late.pull(p);
              const owed = owing(p);
              return (
                <Line key={key} id={key} sel={sel} p={p} verb={m} age={{ since: m.since, mark }}>
                  {of !== BOTS ? (
                    <>
                      {p.author && <Names logins={[p.author]} />}
                      {why(nobodyWhy(p))}
                    </>
                  ) : (
                    <>
                      {why(p.author ?? '')}
                      {owed.length ? (
                        <span className="ot">
                          asked to review: <Names logins={owed} />
                        </span>
                      ) : m.slot === 'fix' && p.head?.failed_steps?.some((s) => s.cause) ? (
                        <Cause p={p} />
                      ) : (
                        why(whyOf(p))
                      )}
                    </>
                  )}
                </Line>
              );
            })}
        </div>
        <Rest of={pulls.length} whole={whole} onWhole={onWhole} />
      </section>
    </div>
  );
}
