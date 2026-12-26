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
import { useId } from 'react';
import { useMore } from '../../lib/focus';
import { keepPlaces } from '../../lib/model/places';
import type { LongWait } from '../../lib/model/team';
import { idOf } from '../../lib/model/teamRows';
import { pullLink } from '../../lib/links';
import { openRow, PullTitle } from '../PullTitle';
import { RepoTag } from '../RepoTag';
import { Age, Names, useHeld, useLast, useLate } from './parts';

const WHO: Record<string, string> = {
  admin: 'an admin of the repository can approve it',
  bot: 'opened by a bot: anyone can take it',
  nobody: 'nobody has the move',
};

export function Longest({ waits, held, shown }: { waits: readonly LongWait[]; held: boolean; shown: number }) {
  const { all, box, more } = useMore<HTMLDivElement>('.lc .tt');
  const now = new Map(waits.map((w) => [idOf(w.p), w]));
  const keys = useHeld([...now.keys()], keepPlaces, held);
  const last = useLast(keys, now);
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
      <div className="lg" role="list" ref={box}>
        {(all ? keys : keys.slice(0, shown)).map((k) => {
          const w = last.get(k)!;
          return <Long key={k} w={w} gone={!now.has(k)} />;
        })}
      </div>
    </section>
  );
}

function Long({ w, gone }: { w: LongWait; gone: boolean }) {
  const { p, who } = w;
  const late = useLate();
  const at = useId();
  return (
    <div role="listitem" className={'lc' + (gone ? ' gone' : '')} onClick={openRow}>
      <span className="h" id={at + 'h'}>
        {gone ? <span className="age">moved</span> : <Age since={w.since} mark={late.of(w)} />}
        <span className={'vb mv-' + w.tone}>
          <i className="sq" />
          {w.verb}
        </span>
        <span className="id">
          <RepoTag repo={p.repo} />#{p.number}
        </span>
      </span>
      <span className="a">
        <PullTitle p={p} to={pullLink(p.repo, p.number)} by={`${at}h ${at}f`} />
      </span>
      <span className="f" id={at + 'f'}>
        {typeof who === 'string' ? (
          WHO[who]
        ) : (
          <>
            <Names logins={who.slice(0, 2)} />
            <span className="cn">{who.length > 2 && `+${who.length - 2} `}can move it</span>
          </>
        )}
      </span>
    </div>
  );
}
