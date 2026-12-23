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

// The small parts the cards of the statistics share.
import type { Said } from '../../lib/model/stats';
import type { IconName } from '../glyphs';

export const EVENT_ICON: Record<string, IconName> = {
  pull_request: 'pr',
  push: 'push',
  cron: 'cron',
  manual: 'manual',
};

/** A change in words; an empty cell when the week before is not known. */
export function Change({ said, className }: { said: Said | undefined; className: string }) {
  return (
    <span
      className={className + (said?.tone ? ' d-' + said.tone : '')}
      title={said ? undefined : 'Nothing to compare with'}
    >
      {said?.text ?? '–'}
    </span>
  );
}
