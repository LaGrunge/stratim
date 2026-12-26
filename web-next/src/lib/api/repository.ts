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

// A repository by its name, turned off or not, with how it stands with its forge.
import { queryOptions } from '@tanstack/react-query';
import { get, HttpError, qs } from './client';
import type { RepoForge, RepoView } from './generated';

export type { RepoForge, RepoView };

/** ref: its name or its id. */
export async function readRepo(ref: string, signal?: AbortSignal): Promise<RepoView> {
  const { items } = await get<{ items: RepoView[] }>('api/v2/repos' + qs({ repo: [ref] }), signal);
  // told as of any that is not there
  if (!items[0]) throw new HttpError(404, 'not_found', 'There is no such repository.');
  return items[0];
}

export const repositoryQ = (name: string) =>
  queryOptions({
    queryKey: ['repository', name],
    queryFn: ({ signal }) => readRepo(name, signal),
    // the server looks by itself: what it found shows without a reload, and rights that are asked for come soon
    refetchInterval: ({ state: { data } }) => (data && data.rights?.state !== 'fresh' ? 5_000 : 60_000),
    retry: false,
  });
