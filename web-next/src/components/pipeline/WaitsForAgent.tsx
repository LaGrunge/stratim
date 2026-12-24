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

// Why the workflows of a pipeline of which none runs wait: for an agent, a place, or
// their limit. Loaded with the first pipeline that does.
import type { PipelineSummary, Waiting } from '../../lib/api/types';
import { APP_BASE } from '../../lib/base';
import { waitForOthers, waitGroups, waitsSince } from '../../lib/model/waitReasons';
import { ago } from '../../lib/model/days';
import { Icon } from '../glyphs';
import './WhyItWaits.css';
import './WaitsForAgent.css';

/** At most so many of its workflows are named. */
const NAMED = 6;

/** Where the agents, or the queue, are changed, for who may. */
function place(why: Waiting, owner: string): { href: string; text: string } | undefined {
  const legacy = `${APP_BASE}legacy/`;
  if (why.settings_of === 'org')
    return { href: `${legacy}org/${encodeURIComponent(owner)}/settings/agents`, text: `Agents of ${owner}` };
  if (why.settings_of !== 'server') return undefined;
  return why.reason === 'queue_paused'
    ? { href: `${legacy}admin/queue`, text: 'Queue' }
    : { href: `${legacy}admin/agents`, text: 'Agents of the server' };
}

export default function WaitsForAgent({ p, now }: { p: PipelineSummary; now: number }) {
  const groups = waitGroups(p, now);
  const others = waitForOthers(p);
  const n = groups.reduce((sum, g) => sum + g.names.length, others.n);
  const owner = p.repo.slice(0, p.repo.lastIndexOf('/'));
  if (!groups.length) return null;
  const since = waitsSince(p, groups);
  return (
    <section className="why" data-testid="why-it-waits">
      <h2>
        Why it waits{' '}
        <span className="c">
          {n === 1 ? '1 workflow' : `${n} workflows`}
          {since && `, ${ago(since, now).replace(/ ago$/, '')}`}
        </span>
      </h2>
      <div className="card">
        {groups.map(({ why, none, names }) => {
          const at = place(why, owner);
          return (
            <div className="wy" key={why.title + why.message}>
              <ul className="wn">
                {names.slice(0, NAMED).map((name) => (
                  <li key={name}>
                    <code>{name}</code>
                  </li>
                ))}
                {names.length > NAMED && <li>and {names.length - NAMED} more</li>}
              </ul>
              <b className={none ? 'none' : undefined}>{why.title}</b>
              <p>{why.message}</p>
              {why.org_agents_only ? (
                <p className="st">
                  <Icon name="gear" size={14} />
                  <span>
                    {at ? (
                      <a className="lnk" href={at.href}>
                        Only on these agents
                      </a>
                    ) : (
                      'Only on these agents'
                    )}{' '}
                    was on when the run was made. A new run or a restart goes by the setting as it is then.
                  </span>
                </p>
              ) : (
                at && (
                  <p className="st">
                    <a className="lnk" href={at.href}>
                      {at.text}
                    </a>
                  </p>
                )
              )}
            </div>
          );
        })}
        {others.text && <p className="wo">{others.text}</p>}
      </div>
    </section>
  );
}
