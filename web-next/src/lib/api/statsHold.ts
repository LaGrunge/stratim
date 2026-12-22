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

// How long an answer of the statistics holds. They are of whole days up to
// yesterday, UTC: read again once an hour for what ended late, and a little
// after midnight for the new day. While the server counts its history they are
// read sooner, but ever less often when the count stands still.

const HOUR_MS = 3600_000;
const DAY_MS = 24 * HOUR_MS;
const COUNTING_MS = 15_000;
/** Not all pages at once after midnight. */
const SPREAD_MS = 10_000 + Math.random() * 110_000;

interface Counted {
  counted_since?: string;
  counting?: boolean;
}
export interface Held {
  data?: Counted;
  dataUpdatedAt: number;
  errorUpdatedAt: number;
}

// the count is the server's: one for the answers of all queries
let since: string | undefined;
let movedAt = 0;

/** Notes how far the server has counted, of each answer. */
export function sawCount<T extends Counted>(answer: T, now = Date.now()): T {
  if (!movedAt || answer.counted_since !== since) {
    since = answer.counted_since;
    movedAt = now;
  }
  return answer;
}

/** The milliseconds until it is read again, from the last read, failed or not. */
export function statsHold({ state }: { state: Held }, spread = SPREAD_MS): number {
  const read = Math.max(state.dataUpdatedAt, state.errorUpdatedAt) || Date.now();
  const whole = Math.min(HOUR_MS, DAY_MS - (read % DAY_MS) + spread);
  // as long again as it has stood
  return state.data?.counting ? Math.min(whole, Math.max(COUNTING_MS, read - movedAt)) : whole;
}

/**
 * What is left of it now, for a timer: one set anew by a mount or a render
 * ends when the one before would have. Once it is over (a read under way, a tab
 * nobody sees), each second.
 */
export function statsLeft(query: { state: Held }): number {
  const now = Date.now();
  const read = Math.max(query.state.dataUpdatedAt, query.state.errorUpdatedAt) || now;
  const left = read + statsHold(query) - now;
  return Math.max(1000, left);
}
