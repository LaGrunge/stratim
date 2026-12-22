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

// What is asked for on Flakes: its address. Apart from flakes.ts, as the
// first screen of any page loads this.
import { isDay } from '../format';
import { firstOf } from '../search';
import { MAX_TEXT } from './pipelines';
import { parseRepos } from './repos';
import { DEFAULT_DAYS, PERIODS } from './statsQuery';

export const STEP_TABS = ['overview', 'failures', 'brief'] as const;
export type StepTab = (typeof STEP_TABS)[number];

export interface FlakesSearch {
  /** none: DEFAULT_DAYS */
  days?: number;
  /** none: the repositories in scope */
  repo?: string[];
  workflow?: string;
  /** the steps whose name has it */
  q?: string;
  /** the pipelines started by hand too */
  manual?: true;
  /** none: the most flakes first */
  sort?: 'lost';
  /** none: the ranking */
  view?: 'map';
  /** the step opened, by its id among the flaky steps */
  step?: number;
  /** none: overview */
  tab?: StepTab;
  /** the only day the failures of the step are told of */
  day?: string;
}

const textOf = (v: unknown) => {
  const s = firstOf(v);
  return typeof s === 'string' && s ? s.slice(0, MAX_TEXT) : undefined;
};

export function validateFlakesSearch(raw: Record<string, unknown>): FlakesSearch {
  const s: FlakesSearch = {};
  const days = Number(firstOf(raw.days));
  if (days !== DEFAULT_DAYS && (PERIODS as readonly number[]).includes(days)) s.days = days;
  const repo = parseRepos([raw.repo ?? ''].flat().join(','));
  if (repo.length) s.repo = repo;
  const workflow = textOf(raw.workflow);
  if (workflow) s.workflow = workflow;
  const q = textOf(raw.q);
  if (q) s.q = q;
  if (String(firstOf(raw.manual)) === 'true') s.manual = true;
  if (firstOf(raw.sort) === 'lost') s.sort = 'lost';
  if (firstOf(raw.view) === 'map') s.view = 'map';
  const step = Number(firstOf(raw.step));
  if (!Number.isSafeInteger(step) || step <= 0) return s;
  s.step = step;
  const tab = firstOf(raw.tab);
  if (tab === 'failures' || tab === 'brief') s.tab = tab;
  const day = textOf(raw.day);
  if (day && s.tab === 'failures' && isDay(day)) s.day = day;
  return s;
}
