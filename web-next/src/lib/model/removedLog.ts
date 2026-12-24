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

/** What to say of a log that was deleted, by the server for its age or by somebody; nothing of another. */
export function removedLog(log?: { line_count: number; deleted?: boolean; expired_at?: string; kept_days?: number }) {
  if (!log?.deleted || log.line_count > 0) return undefined;
  if (!log.expired_at) return { short: 'deleted', full: 'The log was deleted.', why: 'Somebody deleted it.' };
  const after = log.kept_days ? ` after ${log.kept_days} day${log.kept_days === 1 ? '' : 's'}` : '';
  return {
    short: `removed${after}`,
    full: `The log was removed${after}, on ${log.expired_at.slice(0, 10)}.`,
    why: 'Logs are kept for a time only.',
  };
}
