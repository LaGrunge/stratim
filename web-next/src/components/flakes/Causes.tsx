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

// Why a step flakes: the first causes of its flakes, alike ones together, and
// the log around the one chosen.
import { useState } from 'react';
import { useMore } from '../../lib/focus';
import { count } from '../../lib/format';
import type { StepReport } from '../../lib/model/flakes';
import { Glyph } from '../glyphs';
import { Excerpt } from './Excerpt';
import { How } from './How';
import { Meter, RunRef } from './parts';
import './Causes.css';

/** The causes listed at once. */
const CAUSES = 5;

export function Causes({ r }: { r: StepReport }) {
  const [chosen, setChosen] = useState<string>();
  const { all, box, more } = useMore<HTMLDivElement>('.cl');
  const c = r.causes.find((c) => c.signature === chosen) ?? r.causes[0];
  const most = Math.max(r.causes[0]?.flakes ?? 0, r.withoutCause);
  // one more is shown rather than a line that says so
  const shown = all || r.causes.length <= CAUSES + 1 ? r.causes : r.causes.slice(0, CAUSES);
  const rest = r.causes.length - shown.length;
  return (
    <>
      <h3>
        Why it flakes <How of="causes" />
        <span>first causes, alike ones together</span>
      </h3>
      <div className="cls" ref={box}>
        {shown.map((k, i) => (
          <button
            key={k.signature}
            type="button"
            className={'cl' + (k === c ? ' on' : '')}
            aria-pressed={k === c}
            onClick={() => setChosen(k.signature)}
          >
            {i === 0 ? <Glyph kind="cause" size={12} /> : <span />}
            <span className="t">{k.signature}</span>
            <Meter part={k.flakes / most} />
            <b>{k.flakes}</b>
          </button>
        ))}
        {r.withoutCause > 0 && (
          <div className="cl">
            <span />
            <span className="t i3">no cause found in the log</span>
            <Meter part={r.withoutCause / most} />
            <b>{r.withoutCause}</b>
          </div>
        )}
        {rest > 0 && (
          <button type="button" className="lnk cl-m" onClick={() => more(shown.length)}>
            {count(rest, 'more cause')}
          </button>
        )}
      </div>
      {c && (
        <div className="ex2" data-testid="cause-log">
          <div className="xh">
            <span>
              Log of <RunRef f={c.example} /> around the cause
            </span>
            <RunRef f={c.example}>Failing log</RunRef>
            {c.example.passed && (
              <RunRef f={c.example} passed>
                Passing log
              </RunRef>
            )}
          </div>
          <Excerpt key={c.signature} f={c.example} kept={c.excerpt} />
        </div>
      )}
    </>
  );
}
