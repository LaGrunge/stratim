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

// The pull requests that wait too long, the longest first: what each waits
// for, and who can move it.
import { useRef } from 'react';
import { Link } from '@tanstack/react-router';
import { useMore } from '../../lib/focus';
import { pullLink } from '../../lib/links';
import type { LongWait } from '../../lib/model/team';
import { idOf } from '../../lib/model/teamRows';
import { RepoTag } from '../RepoTag';
import { Age, Names, useKept } from './parts';

const WHO: Record<string, string> = {
  admin: 'an admin of the repository can approve it',
  bot: 'opened by a bot: anyone can take it',
  nobody: 'nobody has the move',
};

export function Longest({ waits, held, shown }: { waits: readonly LongWait[]; held: boolean; shown: number }) {
  const { all, box, more } = useMore<HTMLDivElement>('.lc');
  const last = useRef(new Map<string, LongWait>());
  const now = new Map(waits.map((w) => [idOf(w.p), w]));
  const keys = useKept([...now.keys()], held);
  last.current = new Map(keys.map((k) => [k, (now.get(k) ?? last.current.get(k))!]));
  if (!keys.length) return null;
  return (
    <section className="long" aria-label="Longest waits">
      <div className="sec-h">
        <h2>Longest waits</h2>
        {!all && keys.length > shown && (
          <button type="button" className="lnk hint" onClick={() => more(shown)}>
            Show all {keys.length}
          </button>
        )}
      </div>
      <div className="lg" ref={box}>
        {(all ? keys : keys.slice(0, shown)).map((k) => {
          const w = last.current.get(k)!;
          const { p, who } = w;
          return (
            <Link key={k} {...pullLink(p.repo, p.number)} className={'lc' + (now.has(k) ? '' : ' gone')}>
              <span className="h">
                {now.has(k) ? <Age since={w.since} long /> : <span className="age">moved</span>}
                <span className={'vb tn-' + w.tone}>
                  <i className="sq" />
                  {w.verb}
                </span>
                <span className="id">
                  <RepoTag repo={p.repo} />#{p.number}
                </span>
              </span>
              <span className="tt" title={p.title}>
                {p.title}
              </span>
              <span className="f">
                {typeof who === 'string' ? (
                  WHO[who]
                ) : (
                  <>
                    <Names logins={who.slice(0, 2)} />
                    <span className="cn">{who.length > 2 && `+${who.length - 2} `}can move it</span>
                  </>
                )}
              </span>
            </Link>
          );
        })}
      </div>
    </section>
  );
}
