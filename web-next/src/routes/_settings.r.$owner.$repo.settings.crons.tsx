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
import { validateCronsSearch } from '../lib/model/cronsSearch';
import { loadKept, loadScreen } from '../lib/routeData';
import { CronsPage } from '../components/crons/CronsPage';
import narrow from '../components/crons/CronsPhone.css?url';
import frame from '../components/settings/SettingsPhone.css?url';

export const Route = createFileRoute('/_settings/r/$owner/$repo/settings/crons')({
  validateSearch: validateCronsSearch,
  // the settings of the crons are read by the page: its code would be of every page here
  loader: ({ context, params }) =>
    Promise.all([
      loadScreen(frame),
      loadScreen(narrow, loadKept(context.queryClient, q.heads([`${params.owner}/${params.repo}`]))),
    ]),
  component: CronsPage,
});
