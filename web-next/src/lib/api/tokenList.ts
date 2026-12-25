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

// The tokens of bots and agents of the user, without their values: a list the
// pages around them read too.
import { queryOptions } from '@tanstack/react-query';
import { get, qs } from './client';
import type { BotToken, BotTokenPage } from './types';

export const PATH = 'api/v2/bot-tokens';
/** The most the server gives at once. */
const PAGE = 100;

export const tokensQ = () =>
  queryOptions({
    queryKey: ['bot-tokens'],
    queryFn: async ({ signal }) => {
      const all: BotToken[] = [];
      for (let cursor: string | undefined; ; ) {
        const page = await get<BotTokenPage>(PATH + qs({ limit: PAGE, cursor }), signal);
        all.push(...page.items);
        cursor = page.next_cursor;
        if (!cursor) return all;
      }
    },
    staleTime: 10_000,
    retry: false,
    refetchOnWindowFocus: 'always',
  });
