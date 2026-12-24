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
import { runRepoQ } from '../lib/api/runRepo';
import { validateNewCronSearch } from '../lib/model/cronsSearch';
import { loadScreen } from '../lib/routeData';
import { NewCronPage } from '../components/cron/CronFormPage';
import narrow from '../components/cron/CronFormPhone.css?url';
import form from '../components/run/RunPhone.css?url';

export const Route = createFileRoute('/r/$owner/$repo/settings/crons_/new')({
  validateSearch: validateNewCronSearch,
  loader: ({ context: { queryClient }, params }) => {
    void queryClient.prefetchQuery(runRepoQ(queryClient, `${params.owner}/${params.repo}`));
    return Promise.all([loadScreen(form), loadScreen(narrow)]);
  },
  component: NewCronPage,
});
