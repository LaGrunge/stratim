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

// The hints of Flakes: what is counted, what is not, and of which days. They
// say what the server does (server/flakes, server/view/flakes.go): a change
// there is a change here.
import { Hint } from '../Hint';

const HOW = {
  rule: [
    'Flaky steps',
    'A step flaked when it failed and passed on the same code: the same commit checked out, in the same workflow with the same matrix values, config and variables. Which came first does not matter.',
    'For a pull request the commit is the merge that was built, not its head: once the target branch moved on, it is other code, and the runs are not compared.',
    'Failures on different code are never counted: the change between them may be the reason. A step that was killed, canceled or skipped, or whose failure is ignored, neither failed nor passed.',
  ],
  week: [
    'Flakes in 7 days',
    'Failures of steps on code the step passed on too. Days are UTC; a failure is of the day its pipeline was created. The last of the 7 is today, which is not over: the week before is whole, so this one may still catch up with it.',
    'A later pass on the same code turns an earlier failure into a flake, so the days before may still change.',
  ],
  chance: [
    'Forecast',
    'The part of the pipelines of the last 7 days that had a flake, out of those whose code is known. The next one can expect as much only if nothing changes.',
  ],
  lost: [
    'Agent time lost',
    'How long the restarts of workflows ran that only chased flakes: all that had failed before passed on the same code. Each counts once, on the day of what it restarted.',
    'A restart of a workflow that had not failed, or that hit a real failure, is not in it.',
  ],
  pulls: ['Pull requests hit', 'Different pull requests with a flake in the last 7 days.'],
  steps: [
    'What the columns count',
    'Flakes, out of the runs that failed or passed on code that is known. Real: failures on code the step has not passed on; one becomes a flake if it passes there later. PRs: different pull requests with a flake of the step.',
    'Lost: agent time of the restarts that only chased flakes, one of this step among them. A restart that chased those of two steps is told by both, so the rows may add up to more than was lost.',
    'A day is that of the pipelines, UTC. The same step of two workflows, or of two values of a matrix, is two steps.',
  ],
  causes: [
    'Why it flakes',
    'The first cause found in the log of each flake. Causes that differ only in numbers, hashes, times and temporary paths are one; # stands for what differs.',
    'It is where the log first tells of trouble, not a proof of what is wrong.',
  ],
} as const;

export function How({ of, end }: { of: keyof typeof HOW; end?: boolean }) {
  return <Hint id={of} text={HOW[of]} end={end} />;
}
