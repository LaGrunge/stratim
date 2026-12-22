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

import { agoLong, hhmm } from '../lib/model/pipelineList';
import { began } from '../lib/time';

/** When a run began, or was queued: first in the short lists of runs, as in Pipelines. */
export function Began({ run, now }: { run: { started_at?: string; created_at?: string }; now: number }) {
  const at = run.started_at ?? run.created_at;
  return (
    <span className="bgn" title={`${run.started_at ? 'started' : 'queued'} ${hhmm(at)}, ${agoLong(at, now)}`}>
      {began(at, now)}
    </span>
  );
}
