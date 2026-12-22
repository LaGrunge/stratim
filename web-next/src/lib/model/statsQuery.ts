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

// What is asked for on Stats: its address, and how long an answer holds.
// Apart from stats.ts, as the first screen of any page loads this.
import type { StatsReport } from '../api/generated';
import { firstOf } from '../search';
import { parseRepos } from './repos';

const DAY_MS = 86_400_000;

/** The periods offered, in days: whole weeks, as the server takes them. */
export const PERIODS = [14, 28, 56, 84] as const;
export const DEFAULT_DAYS = 28;
export const CUTS = ['workflow', 'event', 'arch'] as const;
export type Cut = (typeof CUTS)[number];

export interface StatsSearch {
  /** none: DEFAULT_DAYS */
  days?: number;
  /** none: the repositories in scope */
  repo?: string[];
  /** what the time is cut by; none: workflow */
  by?: Cut;
  /** the superseded time alone */
  mode?: 'superseded';
  /** the row opened, by its key */
  open?: string;
}

export function validateStatsSearch(raw: Record<string, unknown>): StatsSearch {
  const s: StatsSearch = {};
  const days = Number(firstOf(raw.days));
  if (days !== DEFAULT_DAYS && (PERIODS as readonly number[]).includes(days)) s.days = days;
  const repo = parseRepos([raw.repo ?? ''].flat().join(','));
  if (repo.length) s.repo = repo;
  const by = firstOf(raw.by);
  if (by === 'event' || by === 'arch') s.by = by;
  if (firstOf(raw.mode) === 'superseded') s.mode = 'superseded';
  const open = firstOf(raw.open);
  if (typeof open === 'string' && open) s.open = open;
  return s;
}

/**
 * Whether the server still counts the pipelines from before it began to: it
 * goes back 28 days, so until that many are counted there are more to come.
 */
export function stillCounting(r: Pick<StatsReport, 'counted_since' | 'to'> | undefined): boolean {
  if (!r) return false;
  return !r.counted_since || Date.parse(r.counted_since) > Date.parse(r.to ?? '') - 27 * DAY_MS;
}
