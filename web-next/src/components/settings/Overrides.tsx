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

// The repositories of an organization that set a setting themselves, under it.
import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { readSettings } from '../../lib/api/changeSettings';
import { settingsQ } from '../../lib/api/settings';
import type { SettingOverride } from '../../lib/api/generated';
import { repoName } from '../../lib/model/kind';
import { wordOf, type Spec } from '../../lib/model/fields';
import { repoSettingsLink } from '../../lib/settingsLinks';
import { By } from './By';
import { Foot, useSaving } from './saving';

type Own = readonly SettingOverride[];

export function Overrides({ open, spec, section, own }: { open: boolean; spec: Spec; section: string; own: Own }) {
  // one that follows again stays while the list is open, to undo it
  const [reset, setReset] = useState<Own>([]);
  const gone = reset.filter((r) => !own.some((o) => o.repo_id === r.repo_id));
  const rows = [...own, ...gone].sort((a, b) => (a.repo! < b.repo! ? -1 : 1));
  if (!rows.length || (!open && !gone.length)) return null;
  return (
    <ul className="ovs" aria-label={`Repositories that set their own: ${spec.title}`}>
      {rows.map((o) => (
        <Override
          key={o.repo_id}
          o={o}
          spec={spec}
          section={section}
          onReset={() => setReset([...reset.filter((r) => r.repo_id !== o.repo_id), o])}
        />
      ))}
    </ul>
  );
}

function Override({
  o,
  spec,
  section,
  onReset,
}: {
  o: SettingOverride;
  spec: Spec;
  section: string;
  onReset: () => void;
}) {
  const qc = useQueryClient();
  const id = o.repo_id!;
  const saves = useSaving('repo', id, ['a'], { section, key: spec.key, title: spec.title ?? spec.key });
  const follow = saves.press(() => {
    onReset();
    // as they are now: what it sets is what an undo brings back, and what it follows then may be asked about.
    // Read before, they are not of now; without them it is asked about all the same
    void readSettings(qc, 'repo', id)
      .catch(() => qc.removeQueries({ queryKey: settingsQ.of('repo', id).queryKey }))
      .then(() => saves.save({ [spec.key]: null }, 'It follows the organization.'));
  });
  return (
    <li>
      <div ref={saves.card}>
        <Link className="lnk" {...repoSettingsLink(o.repo!, section, spec.key)} title={o.repo}>
          {repoName(o.repo!)}
        </Link>
        <Foot of={saves} can={!!o.can_change}>
          <span>
            <b>{wordOf(spec, o.value)}</b>
            <By who={o.changed} />
          </span>
          {o.can_change && (
            <button
              type="button"
              className="btn sm quiet"
              aria-label={`Reset to inherited: ${spec.title} of ${o.repo}`}
              onClick={follow}
            >
              Reset to inherited
            </button>
          )}
        </Foot>
      </div>
    </li>
  );
}
