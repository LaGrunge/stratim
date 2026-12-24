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
import { ActionsPage } from '../components/actions/ActionsPage';
import narrow from '../components/actions/ActionsPhone.css?url';

/** The login, then the user's pull requests, what they are to approve and the heads, all at once. */
async function loadActions(qc: QueryClient): Promise<{ me: string }> {
  let me = '';
  const read = async () => {
    const repo = askedRepos();
    me = await loadMe(qc);
    // without a login there are no pull requests of the user to ask for
    await Promise.all([
      me && loadKept(qc, q.pulls({ repo, author: me })),
      loadKept(qc, q.approvals(repo)),
      loadKept(qc, q.heads(repo)),
    ]);
  };
  await loadScreen(narrow, read());
  return { me };
}

// The home page: the user's pull requests by what CI asks of them (Actions v0).
export const Route = createFileRoute('/')({
  loader: ({ context }) => loadActions(context.queryClient),
  component: ActionsPage,
});
