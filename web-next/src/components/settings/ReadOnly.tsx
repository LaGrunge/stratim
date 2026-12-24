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

// What a reader is told who changes nothing here.
import type { SetsAt } from '../../lib/api/settings';
import type { LevelSettings } from '../../lib/api/types';
import { Icon } from '../glyphs';

/** hidden: nothing of the section is told them. */
export function ReadOnly({ at, s, hidden }: { at: SetsAt; s: LevelSettings; hidden?: boolean }) {
  if (s.can_change && !hidden) return null;
  const admins = `admins of the ${at === 'repo' ? 'repository' : 'organization'}`;
  return (
    <p className="ro">
      <Icon name="how" size={14} />
      {s.rights_state !== 'fresh'
        ? `Your rights here are not known yet: until the forge tells them, ${
            hidden ? 'this section is not shown' : 'you can only read these'
          }.`
        : hidden
          ? `Only ${admins} see this section.`
          : `You can read these. Only ${admins} change them.`}
    </p>
  );
}
