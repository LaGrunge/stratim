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

// What the list tells of the places that are closed: what is broken there, or
// about to be.
import { useEffect } from 'react';
import { useQuery } from '@tanstack/react-query';
import { q } from '../../lib/api/client';
import { agentsQ } from '../../lib/api/held';
import { queueQ } from '../../lib/api/queueRead';
import { tokensQ } from '../../lib/api/tokenList';
import { agentsMark } from '../../lib/model/agentsMark';
import { queueMark } from '../../lib/model/queueMark';
import { cronsNote, type Mark } from '../../lib/model/settings';
import type { SettingsPlace } from '../../lib/model/settingsPlaces';
import { tokensMark } from '../../lib/model/tokensMark';

/** It is read again as another place is opened, not sooner than this. */
const OLD_MS = 60_000;

const alarm = (m: Mark | undefined) => (m?.bad || m?.warn ? m : undefined);

/** on: once the open page has what it needs; admin: who is told of the server. */
export function usePlaceMarks(open: SettingsPlace | undefined, on: boolean, admin: boolean) {
  // the sections that show these read them again when the window has the focus: not for a mark
  const all = { enabled: on, staleTime: OLD_MS, refetchOnWindowFocus: false };
  const ofServer = { ...all, enabled: on && admin };
  const states = useQuery({ ...q.repoStates([]), ...all });
  const tokens = useQuery({ ...tokensQ(), ...all });
  const queue = useQuery({ ...queueQ(), ...ofServer });
  const agents = useQuery({ ...agentsQ({ level: 'server', id: 0 }), ...ofServer });

  useEffect(() => {
    // while the place is not known yet they are off, and those that are old are read as they are turned on
    if (!on) return;
    for (const read of admin ? [states, tokens, queue, agents] : [states, tokens])
      if (Date.now() - read.dataUpdatedAt > OLD_MS) void read.refetch({ cancelRefetch: false });
  }, [open?.level, open?.name, open?.forge]);

  return {
    you: alarm(tokensMark(tokens.data, Date.now())),
    server: alarm(queueMark(queue.data)) ?? alarm(agentsMark(agents.data?.items)),
    crons: (repo: string) => cronsNote(states.data?.items.find((s) => s.repo === repo)),
  };
}
