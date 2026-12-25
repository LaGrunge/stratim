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

// The repositories of the server: how each stands with its forge, as the server found
// it when it last looked. It puts the webhooks right itself: here is what it cannot.
import { useMemo } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Link } from '@tanstack/react-router';
import { reposQ, usersQ } from '../../lib/api/peopleList';
import type { ServerRepo } from '../../lib/api/types';
import { count } from '../../lib/format';
import { useClock } from '../../lib/hooks';
import { heirsOf, linkWord, needsHeir, repoHas, repoOrder } from '../../lib/model/people';
import { needsYou, needWord } from '../../lib/model/peopleMark';
import { settingsLink } from '../../lib/settingsLinks';
import { lazyPart } from '../lazyPart';
import type { HandOverProps } from './HandOver';
import { ServerList, Unlisted } from './ServerList';
import { useRows } from './useRows';

const HandOver = lazyPart<HandOverProps>(
  'Who may take it over could not be shown.',
  () => import('./HandOver'),
  <p className="p-h" aria-busy="true" />,
);

const ABOUT =
  'All that were turned on. The server looks every hour whether the forge still has each, and mends its webhook itself; what it cannot mend is told here.';

export default function Repos() {
  const read = useQuery(reposQ());
  return read.data ? (
    <Card all={read.data.items} old={!!read.error} />
  ) : (
    <Unlisted title="Repositories" about={ABOUT} read={read} />
  );
}

function Card({ all, old }: { all: readonly ServerRepo[]; old: boolean }) {
  const now = useClock(60_000);
  const the = useRows<'hand'>('repositories', all);
  const { asked, busy, ask } = the;
  const users = useQuery(usersQ()).data?.items;
  const sorted = useMemo(() => repoOrder(all), [all]);
  const on = all.filter((r) => r.active).length;
  const row = (r: ServerRepo) => {
    const { word, more } = linkWord(r, now);
    return (
      <>
        <div className="nm">
          <Link {...settingsLink('repo', r.full_name)}>{r.full_name}</Link>
        </div>
        <div className="ab">
          {needsYou(r) ? <b className="no">{word}</b> : word}
          {more && <small>{more}</small>}
        </div>
        <div className="st">
          {r.acts_as_id && (
            <>
              acts as{' '}
              <Link className="lnk" {...settingsLink('server', '', 'users', String(r.acts_as_id))}>
                {r.forge?.acts_as}
              </Link>
            </>
          )}
        </div>
        <div className="dos">
          {needsHeir(r) && users && (
            <button
              type="button"
              className="btn sm ask-h"
              aria-label={`Hand over ${r.full_name}`}
              aria-disabled={busy}
              onClick={() => ask(r.id, 'hand')}
            >
              Hand over…
            </button>
          )}
          <Link
            className="btn sm quiet to-s"
            {...settingsLink('repo', r.full_name)}
            aria-label={`Settings of ${r.full_name}`}
          >
            Settings
          </Link>
        </div>
        {asked?.id === r.id && users && (
          <HandOver
            title={`Hand over ${r.full_name}`}
            name={r.full_name}
            of={[{ id: r.id, full_name: r.full_name, state: r.forge?.state ?? '' }]}
            heirs={heirsOf(r.forge_id, r.acts_as_id, users)}
            the={the}
          />
        )}
      </>
    );
  };
  return (
    <ServerList
      title="Repositories"
      one="repository"
      about={ABOUT}
      all={sorted}
      {...{ old, the, row }}
      sum={count(on, 'repository', 'repositories') + (on < all.length ? `, ${all.length - on} turned off` : '')}
      has={repoHas}
      odd={{ is: needsYou, word: needWord }}
      empty="None is turned on yet."
    />
  );
}
