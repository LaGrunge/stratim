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

// A pull request its author has only to merge, as the server judges it: the
// forge lets it, and it is approved or its repository asks for no review. One
// the forge blocks, or that is behind its base, is not (approved_blocked,
// approved_behind), nor is one whose CI ran on an older commit only, or while
// the forge works out anew whether it merges.
import type { PullView } from '../api/types';

export const READY = 'Ready to merge';

/** The move is always the author's in this group. */
export const isReady = (p: Pick<PullView, 'group' | 'also' | 'mergeable'>): boolean =>
  p.group === 'approved_merge' && p.mergeable === 'yes' && !p.also?.includes('ci_outdated');

/** Why it needs no more. */
export const readyWhy = (p: Pick<PullView, 'unreviewed'>): string =>
  p.unreviewed ? 'No review is required here' : 'Approved';
