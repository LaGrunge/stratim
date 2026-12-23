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
import { validateFlakesSearch } from '../lib/model/flakesQuery';
import { askedRepos, loadScreen, openReport } from '../lib/routeData';
import { FlakesPage } from '../components/flakes/FlakesPage';
import narrow from '../components/flakes/FlakesPhone.css?url';

// The steps that failed and passed on the same code; the filters, the view and the step opened in the URL.
export const Route = createFileRoute('/flakes')({
  validateSearch: validateFlakesSearch,
  loaderDeps: ({ search: { repo, days = DEFAULT_DAYS, workflow, manual } }) => ({ repo, days, workflow, manual }),
  // asked for beside the page's code, not waited for, as Stats does
  loader: ({ context: { queryClient }, deps: { repo, days, workflow, manual }, location }) => {
    void openReport(queryClient, q.flakes({ repo: repo ?? askedRepos(), days, workflow, manual }));
    const { step } = validateFlakesSearch(location.search);
    if (step) void queryClient.prefetchQuery(q.flakyStep(step, { days, manual }));
    return loadScreen(narrow);
  },
  // a step opened, or a view, is of the same report
  shouldReload: ({ cause }) => cause !== 'stay',
  component: FlakesPage,
});
