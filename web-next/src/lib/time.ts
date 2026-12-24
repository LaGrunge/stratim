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

// Times as the pages write them, shared by them.

/** 8m, 2h, 1d: how long ago, short, as the mockup writes it. */
export function shortAge(iso: string | undefined, now: number): string {
  if (!iso) return '';
  const s = Math.max(0, Math.round((now - Date.parse(iso)) / 1000));
  if (s < 60) return 'now';
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  if (s < 86400) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
}

/** 8m ago, or just now. */
export function shortAgo(iso: string | undefined, now: number): string {
  const age = shortAge(iso, now);
  return age === 'now' ? 'just now' : age && age + ' ago';
}

/** When a run began, in five characters: 22:26 of today, and how long ago of before: 20m, 2d. */
export function began(iso: string | undefined, now: number): string {
  if (!iso) return '';
  const at = new Date(iso);
  // one a little ahead is the server's clock before ours, not another day
  if (at.getTime() <= now && at.toDateString() !== new Date(now).toDateString()) return shortAge(iso, now);
  return clockTime(iso);
}

/** 03:00, the local time of a moment. */
export const clockTime = (iso: string | undefined) => (iso ? new Date(iso).toTimeString().slice(0, 5) : '');
