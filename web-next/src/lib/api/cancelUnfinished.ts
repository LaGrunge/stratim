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

// The cancel of the pipelines that keep a repository, or all of an organization, from
// being turned off or deleted.
import type { QueryClient, QueryKey } from '@tanstack/react-query';
import { cancelPipeline } from './client';
import type { UnfinishedPipeline } from './generated';

/**
 * Those that no cancel reached yet; what an agent still runs goes on to its end. contents: where
 * they are told. The answer is why some were not, by the id and in the words of whyNot: one that
 * finished meanwhile is among them, and not in the contents.
 */
export async function cancelUnfinished(
  qc: QueryClient,
  contents: QueryKey,
  left: readonly UnfinishedPipeline[],
  whyNot: (e: unknown) => string,
): Promise<ReadonlyMap<number, string>> {
  const not = new Map<number, string>();
  for (const { id, canceled } of left) {
    if (canceled) continue;
    try {
      await cancelPipeline(qc, id!);
    } catch (e) {
      not.set(id!, whyNot(e));
    }
  }
  await qc.invalidateQueries({ queryKey: contents });
  return not;
}
