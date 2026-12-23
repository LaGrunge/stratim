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
import { askedRepos, loadKept, loadScreen } from '../lib/routeData';
import { isOutside, validatePullsSearch } from '../lib/model/pullsSearch';
import { PullsPage } from '../components/pulls/PullsPage';
import narrow from '../components/pulls/PullsPhone.css?url';

// The open pull requests of everybody (v0, CI only); every filter in the URL.
export const Route = createFileRoute('/pulls')({
  validateSearch: validatePullsSearch,
  // asked for beside the page's code, not waited for: the page draws its
  // frame at once, and tells a failed read itself
  loaderDeps: ({ search }) => ({ repo: search.repo }),
  loader: ({ context, deps }) => {
    const repo = askedRepos();
    loadKept(context.queryClient, q.pulls({ repo })).catch(() => undefined);
    // a repository known not to be in scope is asked for beside it
    if (deps.repo && isOutside(deps.repo, repo, undefined))
      context.queryClient.prefetchQuery(q.pulls({ repo: [deps.repo] })).catch(() => undefined);
    return loadScreen(narrow);
  },
  component: PullsPage,
});
