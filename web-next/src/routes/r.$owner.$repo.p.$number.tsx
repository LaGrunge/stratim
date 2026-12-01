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
import { firstOf } from '../lib/search';
import { PipelinePage } from '../components/pipeline/PipelinePage';

export interface PipelineSearch {
  step?: number;
  L?: number;
}

/** A positive integer: of a param given more than once, the first. */
const posInt = (raw: unknown): number | undefined => {
  const v = firstOf(raw);
  const n = typeof v === 'number' ? v : typeof v === 'string' ? Number(v) : NaN;
  return Number.isInteger(n) && n > 0 ? n : undefined;
};

// The pipeline page of the U0 spike (U2 redoes it): its URL carries the
// repository and the pipeline's number, the API reads the pipeline by id.
export const Route = createFileRoute('/r/$owner/$repo/p/$number')({
  validateSearch: (s: Record<string, unknown>): PipelineSearch => ({ step: posInt(s.step), L: posInt(s.L) }),
  loader: async ({ context, params }) => {
    const number = posInt(params.number);
    if (number === undefined) throw notFound();
    const id = await pipelineIdOf(context.queryClient, `${params.owner}/${params.repo}`, number);
    if (id === undefined) throw notFound();
    await context.queryClient.ensureQueryData(q.pipeline(id));
    return { id };
  },
  component: PipelinePage,
});
