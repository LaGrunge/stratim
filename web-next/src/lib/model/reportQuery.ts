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

// What every report by days (Stats, Flakes) is asked for, and how its address
// is read. Apart from their models, as the first screen of any page loads it.
import { firstOf } from '../search';
import { parseRepos } from './repos';

/** The periods offered, in days: whole weeks, as the server takes them. */
export const PERIODS = [14, 28, 56, 84] as const;
export const DEFAULT_DAYS = 28;

/** The query of a report: no repo is all of the user's. */
export interface ReportQuery {
  repo: readonly string[];
  days: number;
}

/** The part of the address that every report has. */
export interface ReportSearch {
  /** none: DEFAULT_DAYS */
  days?: number;
  /** none: the repositories in scope */
  repo?: string[];
}

export function validateReportSearch(raw: Record<string, unknown>): ReportSearch {
  const s: ReportSearch = {};
  const days = Number(firstOf(raw.days));
  if (days !== DEFAULT_DAYS && (PERIODS as readonly number[]).includes(days)) s.days = days;
  const repo = parseRepos([raw.repo ?? ''].flat().join(','));
  if (repo.length) s.repo = repo;
  return s;
}
