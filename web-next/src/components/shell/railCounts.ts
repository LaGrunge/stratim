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
import { useRouterState } from '@tanstack/react-router';
import { pullsAt, q } from '../../lib/api/client';
import { useAfterPaint, useMe } from '../../lib/hooks';
import { isTrouble } from '../../lib/model/kind';
import { myMoves } from '../../lib/model/moves';
import { loadSnapshot } from '../../lib/snapshot';
import { useChosenScope } from '../../lib/prefs';

export interface RailCounts {
  moves: number;
  open: number;
  red: number;
}

/**
 * The counts on the rail: the user's moves and what they are to approve (Actions), the open pull requests
 * of everybody (Pull requests) and the heads that are red or did not start (Main). The same queries as
 * those pages, so a page that shows them pays nothing more; elsewhere they are
 * read after the first paint. Pull requests and Team have the list of everybody, which
 * holds the user's too: nothing else is asked for there. Elsewhere that list
 * is not kept current, so the newest answer in the cache tells: each counts
 * all the open ones.
 */
export function useRailCounts(): RailCounts {
  const ready = useAfterPaint();
  const repo = useChosenScope() ?? [];
  const me = useMe() ?? loadSnapshot<string>('me')?.data;
  const onPulls = useRouterState({
    select: (s) => s.matches.some((m) => m.routeId === '/pulls' || m.routeId === '/team'),
  });
  const mine = useQuery({
    ...q.pulls({ repo, author: me ?? '' }),
    enabled: ready && me !== undefined && !onPulls,
    retry: false,
  });
  const all = useQuery({ ...q.pulls({ repo }), enabled: false });
  const heads = useQuery({ ...q.heads(repo), enabled: ready, retry: false });
  const approvals = useQuery({ ...q.approvals(repo), enabled: ready, retry: false });
  const newest = pullsAt(all) > pullsAt(mine) ? all.data : (mine.data ?? all.data);
  return {
    // none while a part of it is not known
    moves:
      newest && me && approvals.data ? myMoves(newest.items.filter((p) => p.author === me)) + approvals.data.total : 0,
    open: newest?.counts.total ?? 0,
    red: heads.data ? heads.data.items.filter(isTrouble).length : 0,
  };
}
