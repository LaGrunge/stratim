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

// The repositories in scope (model/repos.ts) from the viewer's choice and
// the query cache: for the components and for a route's loader.
import { useQuery, type QueryClient } from '@tanstack/react-query';
import { q } from './api/client';
import type { Repo } from './api/types';
import { autoScope, scopeOf } from './model/repos';
import { getChosenScope, useChosenScope } from './prefs';

export { defaultBranches } from './model/repos';

export interface ScopeState {
  repos: string[];
  /** none chosen: the user's own */
  auto: boolean;
  /** the user's repositories, once read */
  mine: Repo[] | undefined;
  /** why they could not be read */
  error: Error | null;
  retry: () => void;
}

/**
 * The repositories in scope. The user's repositories are read when none are
 * chosen and auto is on (a list whose URL names none), or whenever list is
 * on (the switcher open, Default branches); else they are taken from the
 * cache if they are there. Until they are read an automatic scope is empty.
 */
export function useScope({ auto = true, list = false }: { auto?: boolean; list?: boolean } = {}): ScopeState {
  const chosen = useChosenScope();
  const { data, error, refetch } = useQuery({ ...q.repos(), enabled: (auto && chosen === null) || list, retry: false });
  return {
    repos: chosen ?? autoScope(data),
    auto: chosen === null,
    mine: data?.items,
    error,
    retry: () => void refetch(),
  };
}

/** The repositories in scope for a route's loader: the user's are read first when none are chosen. */
export const loadScope = (qc: QueryClient) => scopeOf(getChosenScope(), () => qc.ensureQueryData(q.repos()));
