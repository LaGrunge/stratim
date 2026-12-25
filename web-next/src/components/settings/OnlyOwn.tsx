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

// Whether the pipelines of an organization, or of one's own repositories, run on
// their own agents only. It is saved at once.
import { useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { onlyOwnQ, setOnlyOwn } from '../../lib/api/agents';
import type { Place } from '../../lib/api/held';
import type { Agent } from '../../lib/api/types';
import { isAtWork } from '../../lib/model/agents';
import { ignoreSecondClick } from '../../lib/secondClick';
import { ONLY } from '../../lib/settingsLinks';
import { Segments } from '../Segments';
import { Unread } from '../Unread';
import { Why } from '../SignedOut';
import { Ask } from './Ask';

const ON_OFF = [
  ['on', 'On'],
  ['off', 'Off'],
] as const;

export function OnlyOwn({ place, agents, aim }: { place: Place; agents: readonly Agent[]; aim: boolean }) {
  const qc = useQueryClient();
  const { data: on, error, isFetching, refetch } = useQuery(onlyOwnQ(place.id));
  /** what it is to be, till the server took it */
  const [to, setTo] = useState<boolean>();
  const [asks, setAsks] = useState(false);
  const [failed, setFailed] = useState<{ known: boolean; why: string }>();
  const [said, setSaid] = useState('');
  const box = useRef<HTMLDivElement>(null);
  const read = on !== undefined;
  useEffect(() => {
    if (aim && read) box.current?.scrollIntoView({ block: 'nearest' });
  }, [aim, read]);
  const mine = place.level === 'you';
  const none = !agents.some(isAtWork);

  const set = async (is: boolean) => {
    if (to !== undefined) return;
    setAsks(false);
    setFailed(undefined);
    setSaid('');
    setTo(is);
    const went = await setOnlyOwn(qc, place, is);
    setTo(undefined);
    if (went.is === 'failed') setFailed(went);
    else setSaid('Saved.');
  };
  if (!read)
    return error && !isFetching ? (
      <Unread
        title="Whether they run on these agents only could not be read."
        error={error}
        onRetry={() => void refetch()}
      />
    ) : (
      <div className="oo wait" aria-busy="true" />
    );
  const is = to ?? on;
  return (
    <div className={'oo' + (aim ? ' aim' : '')} id={ONLY} ref={box} data-testid="only-own">
      <div>
        <h3>Only on these agents</h3>
        <p>
          {is
            ? `Pipelines of ${mine ? 'your own repositories' : 'the organization'} wait for an agent of this list, and never take one of the server.`
            : `Pipelines of ${mine ? 'your own repositories' : 'the organization'} take whichever agent is free, of this list or of the server.`}{' '}
          A change holds for what starts from then on; what waits already goes by what was set as it started.
        </p>
        {is && none && !asks && (
          <p className="warn">
            <b>None of these agents is at work:</b> new pipelines wait until one is.
          </p>
        )}
      </div>
      <Segments
        label="Only on these agents"
        value={is ? 'on' : 'off'}
        options={ON_OFF}
        saved
        onChange={(v) => {
          if (to !== undefined || (v === 'on') === is) return;
          if (v === 'on' && none) return setAsks(true);
          void set(v === 'on');
        }}
      />
      {asks && (
        <Ask
          title="Turn it on?"
          yes="Turn it on"
          doing=""
          bad
          busy={false}
          no="Leave it off"
          onYes={() => {
            ignoreSecondClick();
            void set(true);
          }}
          onNo={() => setAsks(false)}
        >
          None of these agents is at work: every new pipeline would wait until one is.
        </Ask>
      )}
      <p role={failed ? 'alert' : 'status'} className={failed ? 'er' : 'st'}>
        {failed ? (
          <>
            <b>{failed.known ? 'It was not saved.' : 'It is not known whether it was saved.'}</b>{' '}
            <Why text={failed.why} />
          </>
        ) : to !== undefined ? (
          'Saving…'
        ) : (
          said
        )}
      </p>
    </div>
  );
}
