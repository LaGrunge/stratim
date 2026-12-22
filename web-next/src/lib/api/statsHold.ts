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

// How long an answer by days holds. While the server counts its history it is
// read sooner, but ever less often when the count stands still. The
// statistics are of whole days up to yesterday, UTC: read again once an hour
// for what ended late, and a little after midnight for the new day. The
// flakes are of today too: each minute.

const HOUR_MS = 3600_000;
const DAY_MS = 24 * HOUR_MS;
const COUNTING_MS = 15_000;
/** Not all pages at once after midnight. */
const SPREAD_MS = 10_000 + Math.random() * 110_000;
/** A workflow that ends may add a flake. */
const FLAKES_MS = 60_000;

interface Counted {
  counted_since?: string;
  counting?: boolean;
}
export interface Held {
  data?: Counted;
  dataUpdatedAt: number;
  errorUpdatedAt: number;
}

/** The hold of answers that are counted together: whole tells how long one holds once all is counted. */
export function holdOf(whole: (read: number) => number) {
  // the count is the server's: one for the answers of all queries
  let since: string | undefined;
  let movedAt = 0;

  /** Notes how far the server has counted, of each answer. */
  function saw<T extends Counted>(answer: T, now = Date.now()): T {
    if (!movedAt || answer.counted_since !== since) {
      since = answer.counted_since;
      movedAt = now;
    }
    return answer;
  }

  /** The milliseconds until it is read again, from the last read, failed or not. */
  function hold({ state }: { state: Held }): number {
    const read = Math.max(state.dataUpdatedAt, state.errorUpdatedAt) || Date.now();
    // as long again as it has stood
    return state.data?.counting ? Math.min(whole(read), Math.max(COUNTING_MS, read - movedAt)) : whole(read);
  }

  /**
   * What is left of it now, for a timer: one set anew by a mount or a render
   * ends when the one before would have. Once it is over (a read under way, a
   * tab nobody sees), each second.
   */
  function left(query: { state: Held }): number {
    const now = Date.now();
    const read = Math.max(query.state.dataUpdatedAt, query.state.errorUpdatedAt) || now;
    return Math.max(1000, read + hold(query) - now);
  }
  return { saw, hold, left };
}

/** An hour, but not past the midnight of UTC by more than the spread. */
export const wholeDays = (read: number, spread = SPREAD_MS) => Math.min(HOUR_MS, DAY_MS - (read % DAY_MS) + spread);

export const statsAre = holdOf((read) => wholeDays(read));
export const flakesAre = holdOf(() => FLAKES_MS);
