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
// Where what a workflow waits for is changed: the agents, or the queue.
import { Link } from '@tanstack/react-router';
import type { Waiting } from '../../lib/api/types';
import { ONLY, orgSettingsLink, ownSettingsLink } from '../../lib/settingsLinks';

/** A link for who may change it, else the text alone; text: in place of what it leads to. */
export function WaitPlace({ why, owner, text }: { why: Waiting; owner: string; text?: string }) {
  const org = why.settings_of === 'org';
  if (!org && why.settings_of !== 'server') return text;
  if (why.reason === 'queue_paused')
    return (
      <Link className="lnk" {...ownSettingsLink('server', 'queue')}>
        Queue
      </Link>
    );
  return (
    <Link
      className="lnk"
      {...(org
        ? orgSettingsLink(owner, 'agents', text && ONLY, why.settings_forge)
        : ownSettingsLink('server', 'agents'))}
    >
      {text ?? `Agents of ${org ? owner : 'the server'}`}
    </Link>
  );
}
