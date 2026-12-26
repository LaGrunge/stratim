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

// The title of the browser's tab, of every page but the ones of nobody signed in (Door.tsx tells
// theirs by setTitle). It goes by the router and the query cache, beside React: no page is drawn for it,
// and none waits for it.
import type { QueryClient } from '@tanstack/react-query';
import type { AnyRouter } from '@tanstack/react-router';
import { keys } from '../../lib/api/client';
import type { PipelineSummary } from '../../lib/api/types';
import { kindOf, repoName } from '../../lib/model/kind';
import { statusWord } from '../../lib/model/words';
import { setTitle } from '../../lib/title';
import { NAV } from './nav';

/** The page of the router, as far as its title goes. */
export interface Shown {
  routeId: string;
  params: Record<string, string | undefined>;
  search: { repo?: unknown; deploy?: unknown; as?: unknown };
}

/** The state of a pipeline in a word or two: they come first, a tab is narrow. */
export function stateWord(p: Pick<PipelineSummary, 'status' | 'canceled'>): string {
  if (p.status === 'blocked') return 'Needs approval';
  if (p.status === 'canceled' || (p.status === 'killed' && p.canceled)) return 'Canceled';
  return statusWord(p.status, kindOf(p.status));
}

/** pull-requests → Pull requests */
const sentence = (key: string) => key.charAt(0).toUpperCase() + key.slice(1).replaceAll('-', ' ');

/** What the title tells, the most telling first; undefined: the page tells it itself. */
export function titleParts({ routeId: id, params, search }: Shown, p?: PipelineSummary): string[] | undefined {
  // the frame of the settings is in the ids of its pages, not in their addresses
  const routeId = id.replace('/_settings', '');
  const { owner, repo, number, section, org, level } = params;
  if (routeId === '/login' || routeId === '/cli/auth') return undefined;
  if (routeId.startsWith('/r/$owner/$repo/') && owner && repo) {
    const page = routeId.slice('/r/$owner/$repo/'.length);
    if (page === 'p/$number')
      return p
        ? [`${stateWord(p)} #${p.number}`, p.title || p.branch || p.commit.slice(0, 7), repo]
        : [`#${number}`, repo];
    if (page === 'pull/$number') return [`PR #${number}`, repo];
    if (page === 'run') return [search.deploy ? 'Deploy' : 'Run a pipeline', repo];
    if (page.endsWith('$cron')) return ['Cron', repo];
    if (page.endsWith('new')) return ['New cron', repo];
    if (page.endsWith('crons')) return ['Crons', repo, 'Settings'];
    return [...(section ? [sentence(section)] : []), repo, 'Settings'];
  }
  if (routeId === '/settings_/turn-on') return ['Turn on a repository'];
  if (org || level)
    return [...(section ? [sentence(section)] : []), org ?? (level === 'server' ? 'Server' : 'You'), 'Settings'];
  const screen = NAV.find((n) => n.to === routeId)?.label ?? 'Nothing here';
  if (routeId === '/' && typeof search.as === 'string') return [`${screen} of ${search.as}`];
  // a list of one repository by its address
  const only = Array.isArray(search.repo) ? (search.repo.length === 1 ? search.repo[0] : undefined) : search.repo;
  return typeof only === 'string' ? [screen, repoName(only)] : [screen];
}

/** Keeps the title to the page shown, and to the state of the pipeline on it as its events come. */
export function watchTitle(router: AnyRouter, qc: QueryClient) {
  let shown: Shown | undefined;
  let pipeline: number | undefined;
  const tell = () => {
    const parts =
      shown && titleParts(shown, pipeline ? qc.getQueryData<PipelineSummary>(keys.pipeline(pipeline)) : undefined);
    if (parts) setTitle(...parts);
  };
  const look = () => {
    // of an address that leads nowhere it is the root
    const last = router.state.matches.at(-1);
    shown = last && { routeId: last.routeId, params: last.params, search: last.search as Shown['search'] };
    pipeline = last?.routeId === '/r/$owner/$repo/p/$number' ? (last.loaderData as { id?: number })?.id : undefined;
    tell();
  };
  router.subscribe('onResolved', look);
  // the first page may have been there before this
  if (router.state.resolvedLocation) look();
  qc.getQueryCache().subscribe(({ type, query: { queryKey } }) => {
    if (type === 'updated' && pipeline && queryKey[0] === 'pipeline' && queryKey[1] === pipeline) tell();
  });
}
