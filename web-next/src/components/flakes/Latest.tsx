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

// The last flakes of all steps: which run failed, and which passed on the same code.
import type { FlakeFailure } from '../../lib/api/generated';
import { matrixOf, workflowOf } from '../../lib/model/flakes';
import { shortAgo } from '../../lib/time';
import { RepoTag } from '../RepoTag';
import { Origin, Runs } from './parts';

/** The flakes listed. */
const SHOWN = 13;

export function Latest({
  latest,
  now,
  onOpen,
}: {
  latest: readonly FlakeFailure[];
  now: number;
  onOpen: (id: number) => void;
}) {
  return (
    <section className="fk-r" data-testid="latest">
      <h2 className="side-h">
        Latest flakes<span className="r">the runs on the same code</span>
      </h2>
      <div className="card">
        {latest.slice(0, SHOWN).map((f) => (
          <div key={f.failed?.step_id} className="lf">
            <div className="a">
              <button type="button" title={`${f.name}\n${workflowOf(f)}`} onClick={() => onOpen(f.flaky_step_id ?? 0)}>
                {f.name}
                {f.matrix && <small> {matrixOf(f)}</small>}
              </button>
              <time dateTime={f.failed_at}>{shortAgo(f.failed_at, now)}</time>
            </div>
            <div className="b">
              <Runs f={f} />
              <span className="fr">
                <RepoTag repo={f.repo ?? ''} />
                <Origin f={f} />
              </span>
            </div>
          </div>
        ))}
        {!latest.length && <p className="fk-n">None of the latest flakes is of a step with this name.</p>}
      </div>
    </section>
  );
}
