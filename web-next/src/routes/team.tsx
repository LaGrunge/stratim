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
import { firstOf } from '../lib/search';
import { TeamPage } from '../components/team/TeamPage';
import { viewOf, type View } from '../components/team/view';
import narrow from '../components/team/TeamPhone.css?url';

// Who has the move and who waits for whom; which of its two views, in the URL.
export const Route = createFileRoute('/team')({
  validateSearch: (raw: Record<string, unknown>): { view?: View; open?: 'nobody' } => ({
    // undefined too: one that is left out would stay as the address has it
    view: viewOf(firstOf(raw.view)),
    // what nobody will move, opened by a link to it
    open: firstOf(raw.open) === 'nobody' ? 'nobody' : undefined,
  }),
  // asked for beside the page's code, not waited for: the page draws its
  // frame at once, and tells a failed read itself
  loader: ({ context: { queryClient } }) => {
    const repo = askedRepos();
    void loadKept(queryClient, q.pulls({ repo }));
    void loadKept(queryClient, q.people(repo));
    void queryClient.prefetchQuery(q.whoami());
    return loadScreen(narrow);
  },
  component: TeamPage,
});
