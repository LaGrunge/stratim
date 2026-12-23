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

import { createFileRoute, notFound } from '@tanstack/react-router';
import { HttpError, q } from '../lib/api/client';
import { posInt } from '../lib/model/pipelineSearch';
import { loadScreen } from '../lib/routeData';
import { PullPage } from '../components/pull/PullPage';
import narrow from '../components/pull/PullPhone.css?url';

// A pull request: its commits and their attempts, the checks of each, and why
// the head is red (PR page v0, CI only).
export const Route = createFileRoute('/r/$owner/$repo/pull/$number')({
  loader: async ({ context, params }) => {
    const number = posInt(params.number);
    if (number === undefined) throw notFound();
    const css = loadScreen(narrow);
    try {
      await context.queryClient.ensureQueryData(q.pull(`${params.owner}/${params.repo}`, number));
    } catch (e) {
      if (e instanceof HttpError && e.status === 404) throw notFound();
      throw e;
    }
    await css;
    return { number };
  },
  component: PullPage,
});
