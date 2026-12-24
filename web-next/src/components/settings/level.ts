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

// The settings of a repository or an organization by its name, for the frame
// and for a section in it alike.
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { HttpError } from '../../lib/api/client';
import { runRepoQ } from '../../lib/api/runRepo';
import { settingsQ, type SetsAt } from '../../lib/api/settings';
import type { LevelSettings } from '../../lib/api/types';

export const UNREAD = 'The settings could not be read.';

export interface LevelRead {
  id?: number;
  settings?: LevelSettings;
  /** not there, or not for the reader to know of: told alike */
  gone: boolean;
  /** of the last read, when there is nothing to show */
  error?: Error;
  retry: () => void;
}

const is404 = (e: unknown) => e instanceof HttpError && e.status === 404;

export function useLevel(at: SetsAt, name: string): LevelRead {
  const repoQ = useQuery({ ...runRepoQ(useQueryClient(), name), enabled: at === 'repo' });
  const orgsQ = useQuery({ ...settingsQ.orgs(), enabled: at === 'org' });
  const idQ = at === 'repo' ? repoQ : orgsQ;
  const id = at === 'repo' ? repoQ.data?.id : orgsQ.data?.items.find((o) => o.name === name)?.id;
  const setQ = useQuery({ ...settingsQ.of(at, id ?? 0), enabled: id !== undefined });
  const failed = [idQ, setQ].find((r) => !r.data && r.error && !r.isFetching);
  return {
    id,
    settings: setQ.data,
    gone: is404(idQ.error) || is404(setQ.error) || (at === 'org' && !!orgsQ.data && id === undefined),
    error: failed?.error ?? undefined,
    retry: () => void failed?.refetch(),
  };
}

/** Whether organizations and users may have agents of their own; not told until it is known. */
export function useOwnAgents(asked: boolean): boolean {
  const { data, error } = useQuery({ ...settingsQ.schema(), enabled: asked });
  if (!data) return !!error;
  return !!data.sections?.some((s) => s.key === 'agents' && s.levels?.some((l) => l.level === 'org'));
}
