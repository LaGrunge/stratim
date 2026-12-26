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

// The moves as every screen has them: how they are coloured, and how many are the user's.
import type { ApprovalList, HeadList, PullList } from '../api/types';

/** How a move is coloured (UI-DECISIONS §4): fix = fail, review = accent, merge = ok, waiting = idle. */
export type MoveTone = 'bad' | 'warn' | 'acc' | 'good' | 'run' | 'idle';

/**
 * How many moves are the user's, on Actions and in the menu alike: as the server
 * counts them, with what they are to repair and to approve; none while a part of
 * it is not known.
 */
export const countMoves = (
  pulls: Pick<PullList, 'moves'> | undefined,
  heads: Pick<HeadList, 'moves'> | undefined,
  held: Pick<ApprovalList, 'total'> | undefined,
): number | undefined => pulls && heads && held && pulls.moves + heads.moves + held.total;
