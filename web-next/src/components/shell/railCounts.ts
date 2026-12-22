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

import { useQuery } from '@tanstack/react-query';
import { q } from '../../lib/api/client';
import { useAfterPaint, useMe } from '../../lib/hooks';
import { myMoves } from '../../lib/model/pulls';
import { loadSnapshot } from '../../lib/snapshot';
import { useChosenScope } from '../../lib/prefs';

/**
 * The counts on the rail: the user's moves (Actions), the open pull requests
 * of everybody (Pull requests) and the red heads (Main). The same queries as those pages, so a page that shows them pays
 * nothing more; elsewhere they are read after the first paint. The open ones
 * are never asked for: every answer about pull requests counts them all, and
 * the newest of those in the cache tells.
 */
export function useRailCounts(): { moves: number; open: number; red: number } {
  const ready = useAfterPaint();
  const repo = useChosenScope() ?? [];
  const me = useMe() ?? loadSnapshot<string>('me')?.data;
  const pulls = useQuery({ ...q.pulls({ repo, author: me ?? '' }), enabled: ready && me !== undefined, retry: false });
  const all = useQuery({ ...q.pulls({ repo }), enabled: false });
  const heads = useQuery({ ...q.heads(repo), enabled: ready, retry: false });
  const newest = all.dataUpdatedAt > pulls.dataUpdatedAt ? all.data : (pulls.data ?? all.data);
  return {
    moves: pulls.data ? myMoves(pulls.data.items) : 0,
    open: newest?.counts.total ?? 0,
    red: heads.data ? heads.data.items.filter((h) => h.state === 'red').length : 0,
  };
}
