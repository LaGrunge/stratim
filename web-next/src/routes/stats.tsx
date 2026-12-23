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
import { DEFAULT_DAYS } from '../lib/model/reportQuery';
import { validateStatsSearch } from '../lib/model/statsQuery';
import { askedRepos, loadScreen, openReport } from '../lib/routeData';
import { StatsPage } from '../components/stats/StatsPage';
import narrow from '../components/stats/StatsPhone.css?url';

// What the pipelines took, by whole days; the period, the repositories and what is open in the URL.
export const Route = createFileRoute('/stats')({
  validateSearch: validateStatsSearch,
  // asked for beside the page's code, not waited for: the page draws its
  // frame at once, and tells a failed read itself
  loaderDeps: ({ search }) => ({ repo: search.repo, days: search.days }),
  loader: ({ context, deps }) => {
    const query = q.stats({ repo: deps.repo ?? askedRepos(), days: deps.days ?? DEFAULT_DAYS });
    void openReport(context.queryClient, query);
    return loadScreen(narrow);
  },
  component: StatsPage,
});
