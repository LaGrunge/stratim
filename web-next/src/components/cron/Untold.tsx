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

// Why it is not told what a cron would start: not by its files, but by what
// stands before them.
import type { CronPreview } from '../../lib/api/types';

export function Untold({
  p,
  off,
  busy,
  onRead,
}: {
  p: CronPreview;
  /** the repository is turned off */
  off: boolean;
  busy: boolean;
  onRead: () => void;
}) {
  const branch = p.problems.find((x) => x.field === 'branch');
  return (
    <section className="ans o5" aria-label="What will start" data-testid="run-answer">
      {off ? (
        <>
          <h2>It will start nothing</h2>
          <p>What it would start is told once the repository is on.</p>
        </>
      ) : branch ? (
        <>
          <h2>It will start nothing</h2>
          <p>
            Not until it has a branch that is there.
            {!branch.blocks && ' The rest can be changed and saved all the same.'}
          </p>
        </>
      ) : (
        <>
          <h2>Not known what will start</h2>
          <p>
            Its files cannot be read for the same reason. The cron can be saved: its runs start once that is repaired.
          </p>
          <div className="acts">
            <button type="button" className="btn" aria-busy={busy} onClick={onRead}>
              {busy ? 'Reading…' : 'Read again'}
            </button>
          </div>
        </>
      )}
    </section>
  );
}
