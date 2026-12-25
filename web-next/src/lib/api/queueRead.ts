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
// What the queue of the server holds, for its admins.
import { queryOptions } from '@tanstack/react-query';
import { get, HttpError } from './client';
import type { QueueView } from './types';

/** What waits changes without an event: it is read again while it is looked at, in a tab that is shown. */
const POLL_MS = 5_000;

/** Whoever reads it is no admin of the server any more: it is not asked for again. */
export const isShut = (e: unknown) => e instanceof HttpError && e.status === 403;

export const queueQ = (live = false) =>
  queryOptions({
    queryKey: ['queue'],
    queryFn: ({ signal }) => get<QueueView>('api/v2/queue', signal),
    staleTime: 4_000,
    refetchInterval: ({ state }) => live && !isShut(state.error) && POLL_MS,
    refetchOnWindowFocus: live,
    retry: false,
  });
