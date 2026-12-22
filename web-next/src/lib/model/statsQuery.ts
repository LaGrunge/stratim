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

// What is asked for on Stats: its address. Apart from stats.ts, as the first
// screen of any page loads this.
import { firstOf } from '../search';
import { validateReportSearch, type ReportSearch } from './reportQuery';

export const CUTS = ['workflow', 'event', 'arch'] as const;
export type Cut = (typeof CUTS)[number];

export interface StatsSearch extends ReportSearch {
  /** what the time is cut by; none: workflow */
  by?: Cut;
  /** the superseded time alone */
  mode?: 'superseded';
  /** the row opened, by its key */
  open?: string;
}

export function validateStatsSearch(raw: Record<string, unknown>): StatsSearch {
  const s: StatsSearch = validateReportSearch(raw);
  const by = firstOf(raw.by);
  if (by === 'event' || by === 'arch') s.by = by;
  if (firstOf(raw.mode) === 'superseded') s.mode = 'superseded';
  const open = firstOf(raw.open);
  if (typeof open === 'string' && open) s.open = open;
  return s;
}
