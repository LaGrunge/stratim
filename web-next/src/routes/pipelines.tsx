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
import { q } from '../lib/api/client';
import { listQuery, validateListSearch } from '../lib/model/pipelines';
import { loadScreen } from '../lib/routeData';
import { loadScope } from '../lib/scope';
import { PipelinesPage } from '../components/pipelines/PipelinesPage';
import narrow from '../components/pipelines/PipelinesPhone.css?url';

// The pipelines of the repositories in scope; every filter in the URL.
export const Route = createFileRoute('/pipelines')({
  validateSearch: validateListSearch,
  loaderDeps: ({ search }) => search,
  loader: async ({ context, deps }) => {
    const qc = context.queryClient;
    // Default branches reads the user's repositories for theirs, beside the list
    if (deps.scope === 'default') void qc.prefetchQuery(q.repos());
    // Mine needs the user, and a URL without repositories the scope, before
    // the list can be asked: both at once
    const read = async () => {
      const [me, scope] = await Promise.all([
        deps.scope === 'mine' ? qc.ensureQueryData(q.whoami()).then((w) => w.user?.login) : undefined,
        deps.repo ? [] : loadScope(qc),
      ]);
      const query = listQuery(deps, scope, me);
      if (query) await qc.ensureInfiniteQueryData(q.pipelines(query));
    };
    // a failed read, as of a repository the user may not read, is told by the
    // page, with the filters to change
    await loadScreen(narrow, read());
  },
  component: PipelinesPage,
});
