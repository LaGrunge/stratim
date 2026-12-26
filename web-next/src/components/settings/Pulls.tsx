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

// The section Pull requests: what one waits for before it is merged, picked at
// once and undone; under it, the task links.
import type { SetsAt } from '../../lib/api/settings';
import type { LevelSettings, SettingValue } from '../../lib/api/types';
import { REVIEW, REVIEW_KEY, reviewOf, reviewSays, reviewWord, SECTIONS } from '../../lib/model/settings';
import { Segments } from '../Segments';
import { Unread } from '../Unread';
import { SectionHead } from './Frame';
import { From } from './From';
import { UNREAD, useLevel } from './level';
import { ReadOnly } from './ReadOnly';
import { Foot, useSaving } from './saving';
import { TaskLinks } from './TaskLinks';
import { useLanding } from './useLanding';

export function Pulls({ at, name }: { at: SetsAt; name: string }) {
  const { settings: s, error, retry } = useLevel(at, name);
  const is = s && reviewOf(s);
  useLanding(!!s);
  return (
    <>
      <section>
        <SectionHead title="Pull requests">
          {at === 'repo'
            ? 'What a pull request waits for before it is merged.'
            : 'What holds for the repositories that set nothing themselves.'}
          {s?.can_change && ' A pick holds at once.'}
        </SectionHead>
        {s && <ReadOnly at={at} s={s} />}
        {s ? (
          is && <Review key={s.id} at={at} s={s} is={is} />
        ) : error ? (
          <Unread title={UNREAD} error={error} onRetry={retry} />
        ) : (
          <div className="card wait" aria-busy="true" />
        )}
      </section>
      {s?.settings.trackers && <TaskLinks key={s.id} at={at} s={s} />}
    </>
  );
}

const HOLDS = {
  repo: 'Holds now, for the open pull requests too.',
  org: 'Holds now in every repository that sets nothing itself.',
};

function Review({ at, s, is }: { at: SetsAt; s: LevelSettings; is: SettingValue<string> }) {
  const saves = useSaving(at, s.id, ['[role=radio][tabindex="0"]'], {
    section: SECTIONS[at][0]!.key,
    title: 'Review before merge',
  });
  const { pending } = saves.saving;
  const set = (to: string | null) => void saves.save({ [REVIEW_KEY]: to }, HOLDS[at]);
  const inheritedValue = is.inherited ?? '';
  const value = (pending ? (pending[REVIEW_KEY] as string | null) : is.value) ?? inheritedValue;
  const inherited = `inherited is ${reviewWord(inheritedValue)}`;
  return (
    <div
      className="card"
      role="group"
      aria-labelledby={REVIEW_KEY + '-t'}
      ref={saves.card}
      data-setting={REVIEW_KEY}
      data-testid="review-rule"
    >
      <div className="one">
        <div>
          <h3 id={REVIEW_KEY + '-t'}>Review before merge</h3>
          <p>{reviewSays(value)}</p>
        </div>
        {is.can_change ? (
          <Segments
            label="Review before merge"
            value={value}
            options={REVIEW}
            onChange={(v) => {
              if (v !== value) set(v);
            }}
            saved
          />
        ) : (
          <span className="val">{reviewWord(value)}</span>
        )}
      </div>
      <Foot of={saves} can={is.can_change}>
        {is.own !== undefined ? (
          <>
            <span>
              {is.can_change ? (
                <b className="here">Set here</b>
              ) : (
                `Set by the ${at === 'repo' ? 'repository' : 'organization'}`
              )}
              , {inherited}
            </span>
            {is.can_change && (
              <button type="button" className="btn sm quiet" onClick={saves.press(() => set(null))}>
                Reset to inherited
              </button>
            )}
          </>
        ) : is.from === 'default' ? (
          <span>The server’s default</span>
        ) : (
          <span>
            From <From name={is.from_name ?? 'the organization'} />
          </span>
        )}
      </Foot>
    </div>
  );
}
