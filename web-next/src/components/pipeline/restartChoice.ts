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

// What the button of a restart may do; what each would run is in Restart.tsx, loaded with
// the first pipeline that failed, and what a restart has besides in Restarted.tsx, with the first of those.
import { createElement } from 'react';
import { lazyPart } from '../lazyPart';
// with the styles of the page: those that come after them make each later drawing of the page slower
import './Restart.css';

export type Choice = 'failed' | 'full';

/** The words of the button: the same whatever the plan tells. */
export const CHOICES: Record<Choice, string> = { failed: 'Restart from failed', full: 'Full restart' };

export const loadRestart = () => import('./Restart');
/** Holds the place of the line of the plan. */
export const PLAN_TO_COME = createElement('div', { className: 'rp-line' });
export const PlanLine = lazyPart(
  'What a restart runs could not be shown.',
  async () => ({ default: (await loadRestart()).PlanLine }),
  PLAN_TO_COME,
);
export const RestartChoice = lazyPart(
  'The choice of a restart could not be opened.',
  async () => ({ default: (await loadRestart()).RestartChoice }),
  null,
  true,
);

const restarted = () => import('./Restarted');
const UNREAD = 'What the runs before did could not be shown.';
export const RestartOf = lazyPart(
  UNREAD,
  async () => ({ default: (await restarted()).RestartOf }),
  createElement('div', { className: 'ro' }),
);
export const RanIn = lazyPart(
  UNREAD,
  async () => ({ default: (await restarted()).RanIn }),
  createElement('p', { className: 'ri' }),
);
