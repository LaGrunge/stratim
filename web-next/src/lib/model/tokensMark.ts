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

// Which tokens work and which end soon, as the pages around them tell it.
import type { BotToken } from '../api/types';
import type { Mark } from './settings';

export const HOUR = 3600_000;
export const DAY = 24 * HOUR;

/** Those that work, and those that ended or were revoked. */
export const isLive = (t: BotToken, now: number) => t.status === 'active' && Date.parse(t.expires_at) > now;

/** One that is needed on and ends within a week, or within the last quarter of a shorter life. */
export function endsSoon(t: BotToken, now: number): boolean {
  const end = Date.parse(t.expires_at);
  return isLive(t, now) && !t.renewed_by && end - now < Math.min(7 * DAY, (end - Date.parse(t.created_at)) / 4);
}

/** What the section tells of itself in the list of them. */
export function tokensMark(all: readonly BotToken[] | undefined, now: number): Mark | undefined {
  const live = all?.filter((t) => isLive(t, now)) ?? [];
  const soon = live.filter((t) => endsSoon(t, now)).length;
  if (soon) return { text: `${soon} ${soon === 1 ? 'ends' : 'end'} soon`, warn: true };
  return live.length ? { text: String(live.length), plain: true } : undefined;
}
