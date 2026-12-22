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

// The hint of each measure: what is counted, what is not, and of which days.
// It says what the server does (server/stats/count.go, server/view/stats.go):
// a change there is a change here.
import { Icon } from '../glyphs';
import { usePopover } from '../../lib/hooks';

export type Measure = 'time' | 'where' | 'verdict' | 'red' | 'superseded' | 'pulls';

export const HOW: Record<Measure, (days: number) => [string, ...string[]]> = {
  time: () => [
    'Agent time',
    'The time agents spent on workflows: from the start of each to its end, added up. Two workflows at once count twice. Killed ones count until they stopped. Waiting for an agent is not in it.',
    'A pipeline counts once all of it has ended, on the day it was created. Whole days, UTC; today is left out. The last 7 days are compared with the 7 before.',
    'Slowed most: the workflow whose median grew by the largest part, from 5% and 10 seconds on, among those with 10 hours of agent time in all and 5 runs that passed or failed in each of the two weeks; then its step that grew by the most seconds.',
  ],
  where: (days) => [
    'Where the time goes',
    `Agent time and runs of the ${days} days. A run of a workflow or an architecture is a workflow; a run of an event is a pipeline. The variants of a matrix count as one workflow.`,
    'Median is how long a run that passed or failed took in the last 7 days; those stopped before their end tell no duration. The change is against the 7 days before, told from 5% and 10 seconds on; of agent time from 3% on.',
    'Steps may run at once, so they need not add up to their workflow. Services, detached and skipped steps are left out.',
  ],
  verdict: () => [
    'Push → verdict',
    'From the pipeline created, or approved if it waited for that, to its end by itself: passed, failed, timed out or in error. The median of the last 7 days, within 1% or a second.',
    'Pushes and pull requests of which something ran. Superseded and stopped pipelines gave no verdict; restarts are not counted.',
  ],
  red: () => [
    'Red runs of the default branch',
    'Pushes to the default branch that failed, timed out or ended in error, out of all that ended by themselves, in the last 7 days. A config that does not parse is red too, and so is a flake: it was red when people looked.',
    'Superseded and stopped runs are left out. A restart is not counted, and does not make a red run green here.',
  ],
  superseded: () => [
    'Superseded',
    'Agent time of the pipelines canceled because a newer one replaced them, out of all agent time in the last 7 days. All their workflows count, also those that had ended.',
    'Pipelines a person stopped are not in it.',
  ],
  pulls: (days) => [
    'Most expensive pull requests',
    `Agent time of all the pipelines of a pull request created in these ${days} days, restarts and superseded ones included: the 20 that took most.`,
    'A workflow that a restart took over counts once, where it ran.',
  ],
};

/** The "i" by a heading that opens the hint. */
export function How({ of, days, end }: { of: Measure; days: number; end?: boolean }) {
  const { open, setOpen, ref } = usePopover<HTMLSpanElement>();
  const [title, first, ...rest] = HOW[of](days);
  return (
    <span className="how" ref={ref}>
      <button
        type="button"
        aria-label={`How it is counted: ${title}`}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        data-how={of}
      >
        <Icon name="how" size={15} />
      </button>
      {open && (
        <span className={'pop' + (end ? ' end' : '')} role="note">
          <b>{title}</b>
          <span className="p">{first}</span>
          {rest.map((p) => (
            <span key={p} className="p i3">
              {p}
            </span>
          ))}
        </span>
      )}
    </span>
  );
}
