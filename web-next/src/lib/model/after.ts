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

// What a step with an `after` is told with: how its commands ended first, then the key of the config.
import type { Step } from '../api/types';
import { clockTime } from '../time';
import { kindOf, type Kind } from './kind';

/** The commands ended, and the after runs or ended: what is told of both. */
export interface AfterTold {
  /** the look of how the commands ended */
  kind: Kind;
  commands: string;
  /** what follows "after:" */
  after: string;
  runs: boolean;
  /** the number of its first line in the log, once it began */
  from?: number;
}

const bare = (error: string | undefined) => (error ?? '').replace(/^after:? /, '');

function endOf(status: string | undefined, exit: number | undefined, error: string | undefined): string {
  switch (status) {
    case 'success':
      return 'passed';
    case 'killed':
      return /canceled$/.test(error ?? '') ? 'stopped: canceled' : 'stopped';
    case 'timeout':
      return error ? `stopped: ${bare(error)}` : 'stopped: ran too long';
    default:
      return exit ? `failed, exit\u00a0code\u00a0${exit}` : error ? `failed: ${bare(error)}` : 'failed';
  }
}

/** undefined of a step without an after, or whose commands did not end yet. */
export function afterOf(s: Step): AfterTold | undefined {
  const a = s.after;
  if (!a?.commands_status) return undefined;
  const runs = a.status === 'running';
  const ended = endOf(
    a.commands_status,
    a.commands_exit_code,
    a.commands_status === 'killed' ? a.commands_error : undefined,
  );
  const until = clockTime(a.until);
  return {
    kind: kindOf(a.commands_status as Step['status']),
    commands: 'Commands ' + ended,
    after: runs ? 'running' + (until && `, until ${until} at most`) : endOf(a.status, a.exit_code, a.error),
    runs,
    from: a.log_from,
  };
}

/** Of a service, or a detached step. */
export const BESIDE = 'Runs beside the other steps, and is stopped once they end';
