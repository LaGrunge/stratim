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

// The event stream of the tab, and what it keeps current.
import type { QueryClient } from '@tanstack/react-query';
import { api } from '../api/client';
import { mark } from '../perf';
import { createListLive } from './lists';
import { createRollupLive } from './rollups';
import { createLiveStream } from './stream';

/** EventSource sends the session cookie of the same origin. */
export function openLive(qc: QueryClient) {
  const rollups = createRollupLive(qc);
  const lists = createListLive({ qc, fetchOne: (repo, number) => api.pipelineByNumber(repo, number) });
  return createLiveStream({
    qc,
    openSource: (url) => new EventSource(url),
    onEvent: (ev) => {
      if (ev.type === 'step.failed' && ev.step_id) mark('sse:step.failed:' + ev.step_id);
    },
    onBatch: (evs) => {
      lists.apply(evs);
      rollups.apply(evs);
    },
  });
}
