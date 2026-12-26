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

// How many users, organizations and repositories there are, and how many need a person.
import type { ServerRepo } from '../api/types';
import type { Mark } from './settings';

/** Whether a person is to do something for the server to be told of its pushes. */
export const needsYou = (r: ServerRepo) =>
  r.active && (!r.acts_as_id || ['no_access', 'not_found', 'unsettled'].includes(r.forge?.state ?? ''));

export const needWord = (n: number) => `${n} ${n === 1 ? 'needs' : 'need'} you`;

export function reposMark(all: readonly ServerRepo[] | undefined): Mark | undefined {
  if (!all?.length) return undefined;
  const n = all.filter(needsYou).length;
  return n ? { text: needWord(n), bad: true } : countMark(all);
}
export const countMark = (all: readonly unknown[] | undefined): Mark | undefined =>
  all?.length ? { text: String(all.length), plain: true } : undefined;
