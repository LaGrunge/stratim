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

// The last week in one card: its flakes against the week before, all weeks by
// day, and three facts of the week.
import { useCallback, type ReactNode } from 'react';
import { chance, dayGap, lead, weekFact, type Fact, type Flakes } from '../../lib/model/flakes';
import { DayChart } from '../charts/DayChart';
import { How } from './How';
import './Week.css';

export function Week({ f }: { f: Flakes }) {
  const l = lead(f);
  const gap = useCallback((d: number) => dayGap(f, d), [f]);
  return (
    <section className="card wk" aria-label="The last week" data-testid="week">
      <div className="ld">
        <strong>{l.value}</strong>
        <div>
          <h2>
            {l.title} <How of="week" />
          </h2>
          <span>
            {l.before}
            {l.change && (
              <>
                , <em className={'d-' + l.change.tone}>{l.change.text}</em>
              </>
            )}
            <small>today so far included</small>
          </span>
        </div>
      </div>
      <DayChart
        dates={f.dates}
        counted={f.counted}
        gap={gap}
        whole={{ name: 'Flakes', values: f.days }}
        format={String}
      />
      <dl>
        <Told name="Forecast" how={<How of="chance" />} {...chance(f)} />
        <Told name="Agent time lost" how={<How of="lost" />} {...weekFact(f, 'lost_s')} />
        <Told name="Pull requests hit" how={<How of="pulls" end />} {...weekFact(f, 'pulls_hit')} />
      </dl>
    </section>
  );
}

function Told({ name, how, value, rest, more }: Fact & { name: string; how: ReactNode }) {
  return (
    <div>
      <dt>
        {name} {how}
      </dt>
      <dd>
        <b>{value}</b> {rest && <span className={rest.endsWith('before') ? 'was' : undefined}>{rest}</span>}
        {more && <span className="more"> {more}</span>}
      </dd>
    </div>
  );
}
