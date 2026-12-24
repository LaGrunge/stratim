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

import type { LogMeta, Step } from '../api/types';

/** What to say of a log that was deleted, by the server for its age or by somebody; nothing of another. */
export function removedLog(log?: { line_count: number; deleted?: boolean; expired_at?: string; kept_days?: number }) {
  if (!log?.deleted || log.line_count > 0) return undefined;
  if (!log.expired_at)
    return { short: 'deleted', full: 'Somebody deleted the log.', why: 'The result of the step stays.' };
  const after = log.kept_days ? ` after ${log.kept_days} day${log.kept_days === 1 ? '' : 's'}` : '';
  return {
    short: `removed${after}`,
    full: `The log was removed${after}, on ${log.expired_at.slice(0, 10)}.`,
    why: 'Logs are kept for a time only. The result of the step stays.',
  };
}

/** Of a step that ran in a run before and is not run again: its log is known to be gone before it is asked for. */
export function removedBefore(s: Step, log?: LogMeta) {
  if (!s.log_gone && !removedLog(log)) return undefined;
  const why = s.ignored ? 'The result of the step stays.' : 'The step still counts as passed.';
  if (!s.there) return { short: 'deleted', full: `#${s.ran_in} was deleted, and its logs with it.`, why };
  const days = log?.expired_at && log.kept_days;
  return {
    short: 'removed',
    full: `The log of #${s.ran_in} was removed${days ? `: logs are kept ${days} day${days === 1 ? '' : 's'}` : ''}.`,
    why,
  };
}
