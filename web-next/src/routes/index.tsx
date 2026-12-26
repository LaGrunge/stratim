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
import { createFileRoute } from '@tanstack/react-router';
import type { QueryClient } from '@tanstack/react-query';
import { q } from '../lib/api/client';
import { askedRepos, loadKept, loadMe, loadScreen } from '../lib/routeData';
import { lateLeft } from '../components/actions/late';
import { personKey } from '../lib/model/person';
import { firstOf } from '../lib/search';
import { ActionsPage } from '../components/actions/ActionsPage';
import narrow from '../components/actions/ActionsPhone.css?url';

/**
 * The login, then the pull requests they have to do with, what they are to approve and the heads, all at once.
 * The last two are not waited for as long as the first.
 */
async function loadActions(qc: QueryClient, asked: string | undefined): Promise<{ me: string }> {
  let me = '';
  const read = async () => {
    const repo = askedRepos();
    me = await loadMe(qc);
    // without a login there are no pull requests of the user to ask for
    const as = asked && personKey(asked) !== personKey(me) ? asked : undefined;
    const pulls = q.pulls({ repo, person: as ?? me });
    const rest = Promise.all([!as && loadKept(qc, q.approvals(repo)), loadKept(qc, q.heads(repo))]);
    if (me) await loadKept(qc, pulls);
    const left = lateLeft(qc.getQueryState(pulls.queryKey)?.dataUpdatedAt ?? 0);
    await Promise.race([rest, new Promise((done) => setTimeout(done, left))]);
  };
  await loadScreen(narrow, read());
  return { me };
}

// The home page: whose move it is, for the user.
export const Route = createFileRoute('/')({
  // whose queue it is, when it is another's
  validateSearch: (raw: Record<string, unknown>): { as?: string } => ({
    as: String(firstOf(raw.as) ?? '').trim() || undefined,
  }),
  loaderDeps: ({ search: { as } }) => ({ as }),
  loader: ({ context, deps }) => loadActions(context.queryClient, deps.as),
  component: ActionsPage,
});
