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

// The cell of a row that tells what its pull request waits for, whom, and for
// how long. In the row what else stands in the way is beside its CI.
import { markOf } from '../../lib/model/team';
import { whyWait, type PullWait } from '../../lib/model/pullWaits';
import { shortAge } from '../../lib/time';
import { Names, useName } from '../Names';
import { Waited } from '../Waited';

export function WaitsFor({ w, now }: { w: PullWait; now: number }) {
  const name = useName();
  const [first, ...rest] = w.who;
  const others = rest.map((x) => name(x.login) + (x.since ? ` ${shortAge(x.since, now)}` : ''));
  return (
    // named, and not by a word that is not drawn: such words of every row make the scrolling heavier
    <div className="tn" role="group" aria-label="Waits for" data-testid="waits-for">
      <div className={'vb mv-' + w.tone}>
        <i className="sq" aria-hidden="true" />
        <span title={whyWait(w)}>{w.verb}</span>
        {w.since && <Waited since={w.since} mark={markOf(w, now)} now={now} />}
      </div>
      <div className={'wh' + (first && name(first.login) === 'you' ? ' self' : '')}>
        {first ? <Names logins={[first.login]} size={18} /> : <span title={w.why ?? w.text}>{w.text}</span>}
        {others.length > 0 && (
          <span className="i3" role="img" title={others.join('\n')} aria-label={`and ${others.join(', ')}`}>
            +{others.length}
          </span>
        )}
      </div>
    </div>
  );
}
