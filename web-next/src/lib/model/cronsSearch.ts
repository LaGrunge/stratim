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

// The filters of the crons as URL search params: what the router needs of them on every page.
import { firstOf } from '../search';
import { textParam } from './pipelines';

export const SHOWS = ['all', 'files', 'here', 'broken'] as const;
export type Show = (typeof SHOWS)[number];

/** The search params of the page; what is left out is the default. */
export interface CronsSearch {
  show?: Exclude<Show, 'all'>;
  q?: string;
  /** the one a link leads to */
  cron?: string;
}

/** The router's validateSearch: what is not understood is dropped. */
export function validateCronsSearch(raw: Record<string, unknown>): CronsSearch {
  const s: CronsSearch = {};
  const show = firstOf(raw.show);
  if (show !== 'all' && (SHOWS as readonly unknown[]).includes(show)) s.show = show as CronsSearch['show'];
  const text = textParam(raw.q);
  if (text) s.q = text;
  const cron = textParam(raw.cron);
  if (cron) s.cron = cron;
  return s;
}

/** The form of a new cron: the id of the one it copies. */
export function validateNewCronSearch(raw: Record<string, unknown>): { copy?: number } {
  const copy = Number(firstOf(raw.copy));
  return Number.isInteger(copy) && copy > 0 ? { copy } : {};
}
