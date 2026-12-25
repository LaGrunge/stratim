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

// The users, organizations and repositories of the server, as they are read. Apart from
// their changes: every page of the server tells how many there are.
import { queryOptions } from '@tanstack/react-query';
import { get } from './client';
import type { OrgContents, ServerOrg, ServerRepo, UserContents, UserList } from './types';

/** The key of all of them. */
export const people = ['people'] as const;
export const listQ = <T>(of: string, path: string) =>
  queryOptions({
    queryKey: [...people, of],
    queryFn: ({ signal }) => get<T>(path, signal),
    staleTime: 10_000,
    retry: false,
    // another admin may have changed it meanwhile
    refetchOnWindowFocus: 'always',
  });
export const usersQ = () => listQ<UserList>('users', 'api/v2/users');
export const orgsQ = () => listQ<{ items: ServerOrg[] }>('orgs', 'api/v2/server/orgs');
export const reposQ = () => listQ<{ items: ServerRepo[] }>('repos', 'api/v2/server/repos');

/** What is lost with one, read as it is asked: never what was. */
const contentsQ = <T>(path: string) =>
  queryOptions({
    queryKey: [...people, 'contents', path],
    queryFn: ({ signal }) => get<T>(path, signal),
    staleTime: 0,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
  });
export const userContentsQ = (id: number) => contentsQ<UserContents>(`api/v2/users/${id}/contents`);
export const orgContentsQ = (id: number) => contentsQ<OrgContents>(`api/v2/orgs/${id}/contents`);
