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

// What a list of pull requests does not hold, in the words of the screens that list them.
import type { PullList, PullView } from '../api/types';
import { forgeName } from '../forge';

/** The repositories whose list is not whole, by why; with only, of that repository. */
export function listTroubles(
  list: Pick<PullList, 'errors'> | undefined,
  only?: string,
): {
  warming: string[];
  stale: string[];
  reviews_stale: string[];
  inactive: string[];
  down: string[];
} {
  const out = {
    warming: [] as string[],
    stale: [] as string[],
    reviews_stale: [] as string[],
    inactive: [] as string[],
    down: [] as string[],
  };
  // a code this client does not know: not listed, as the forge not answering
  for (const e of list?.errors ?? [])
    if (only === undefined || e.repo === only)
      (Object.hasOwn(out, e.code) ? out[e.code as keyof typeof out] : out.down).push(e.repo);
  return out;
}

/** Whether every repository (or only that one) was read, if a while ago: an empty list then tells that none is open. */
export function isWhole(list: Pick<PullList, 'errors'>, only?: string): boolean {
  const { warming, inactive, down } = listTroubles(list, only);
  return !warming.length && !inactive.length && !down.length;
}

/** The forge of repositories by the pages of their own pull requests; undefined unless it is one, and known for each. */
export function forgeOf(items: readonly PullView[], repos: readonly string[]): string | undefined {
  const names = new Set(repos.map((r) => forgeName(items.find((p) => p.repo === r && p.url)?.url)));
  return names.size === 1 ? [...names][0] : undefined;
}

/** a, b and c */
export function listNames(names: readonly string[]): string {
  return names.length < 2 ? (names[0] ?? '') : `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`;
}
