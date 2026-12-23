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
import { q } from '../lib/api/client';
import { pipelineIdOf } from '../lib/api/resolve';
import { posInt, validatePipelineSearch } from '../lib/model/pipelineSearch';
import { loadScreen } from '../lib/routeData';
import { PipelinePage } from '../components/pipeline/PipelinePage';
import narrow from '../components/pipeline/PipelinePhone.css?url';

// The pipeline page: its URL carries the repository and the pipeline's
// number, the API reads the pipeline by id. Search params: step, L (a line
// or a range a-b), workflow (a workflow's pid, from the forge's status links).
export const Route = createFileRoute('/r/$owner/$repo/p/$number')({
  validateSearch: validatePipelineSearch,
  loader: async ({ context, params }) => {
    const number = posInt(params.number);
    if (number === undefined) throw notFound();
    const css = loadScreen(narrow);
    const id = await pipelineIdOf(context.queryClient, `${params.owner}/${params.repo}`, number);
    if (id === undefined) throw notFound();
    await context.queryClient.ensureQueryData(q.pipeline(id));
    await css;
    return { id };
  },
  component: PipelinePage,
});
