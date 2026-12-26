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

// Whom and what the user waits for: each once, with all that waits for them.
import type { ReactNode } from 'react';
import { Link } from '@tanstack/react-router';
import type { PullView } from '../../lib/api/types';
import { pullLink } from '../../lib/links';
import { markOf, nobodyWhy, personKey, type Wait, type WaitGroup, idOf, tasksOf } from '../../lib/model/team';
import { human, splitTicket } from '../../lib/model/words';
import { Glyph, Icon } from '../glyphs';
import { Face, useName, useTold } from '../Names';
import { Waited } from '../Waited';

/** Those of whom it is told how long. */
const AGED: readonly Wait['kind'][] = ['person', 'ci', 'admin'];
/** What stands in place of a person, and what of it. */
const KINDS: Record<Exclude<Wait['kind'], 'person'>, { icon: ReactNode; label: string; what: string }> = {
  ci: { icon: <Glyph kind="run" size={13} />, label: 'CI', what: 'running' },
  admin: { icon: <Icon name="check" size={14} />, label: 'an admin', what: 'to approve the run' },
  unread: { icon: <Icon name="clock" size={14} />, label: 'not known yet', what: 'the reviews are being read' },
  nobody: { icon: <Icon name="more" size={14} />, label: 'nobody', what: 'it is nobody’s move' },
  rest: { icon: <Icon name="more" size={14} />, label: 'nothing', what: 'that is known here' },
};

/** What else there is to tell of it: that the user is to remind, or how far the run is. */
function more({ p, of, kind }: Wait, whose: string, word: string): string {
  if (of === 'review' && p.group === 'reviewers_silent' && p.movers?.some((l) => personKey(l) === personKey(whose)))
    return `reminder is ${word}`;
  if (kind === 'ci' && p.head?.steps_total) return progress(p.head);
  if (kind === 'rest') return p.group === 'dnm' ? 'do not merge' : 'its reviews are not told here';
  return kind === 'nobody' ? nobodyWhy(p) : '';
}

const progress = ({ steps_ok, steps_total, eta_s }: NonNullable<PullView['head']>) =>
  `${steps_ok} of ${steps_total} ok` + (eta_s ? ` · ETA ${human(eta_s).replace(/ \d+s$/, '')}` : '');

/** of: the login of another whose waits they are. */
export function WaitsFor({ waits, of }: { waits: readonly WaitGroup[]; of: string | undefined }) {
  const { me = '', now } = useTold();
  const name = useName();
  return (
    <section className="side byp" data-testid="waits-for">
      <h2 className="side-h">
        {of ? 'They' : 'You'} wait for
        <Link to="/team" search={{ view: 'waits' }} className="r">
          who waits for whom
        </Link>
      </h2>
      <div className="card">
        {!waits.length && <div className="side-empty">Nobody.</div>}
        {waits.map(({ key, kind, on, waits }) => {
          const is = kind === 'person' ? undefined : KINDS[kind];
          return (
            <section key={key} className="who1">
              {on ? <Face login={on.login} size={28} /> : <Ring>{is?.icon}</Ring>}
              <div className="w">
                <h3>
                  {on ? (
                    <Link
                      to="/"
                      search={on.key === personKey(me) ? {} : { as: on.login }}
                      title={`The queue of ${on.login}`}
                    >
                      {name(on.login)}
                    </Link>
                  ) : (
                    is?.label
                  )}{' '}
                  <span className="i3">
                    {on
                      ? tasksOf(waits)
                          .map((t) => t.to)
                          .join(', ')
                      : is?.what}
                  </span>
                </h3>
                {waits.map((w) => {
                  const says = more(w, of ?? me, of ? 'theirs' : 'yours');
                  return (
                    <Link key={idOf(w.p) + w.what} className="wl" title={w.p.title} {...pullLink(w.p.repo, w.p.number)}>
                      <span className="n">#{w.p.number}</span>
                      <span className="x">{splitTicket(w.p.title)[1]}</span>
                      {AGED.includes(kind) && <Waited since={w.since} mark={markOf(w, now)} now={now} />}
                      {says && <span className="i3 more">{says}</span>}
                    </Link>
                  );
                })}
              </div>
            </section>
          );
        })}
      </div>
    </section>
  );
}

const Ring = ({ children }: { children: ReactNode }) => (
  <span className="hole" style={{ width: 28, height: 28 }} aria-hidden="true">
    {children}
  </span>
);
