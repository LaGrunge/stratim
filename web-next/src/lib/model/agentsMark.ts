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

// Which agents are not at work though they should be, for the count beside the
// section. Apart from agents.ts, which only the section reads.
import type { Agent } from '../api/types';
import type { Mark } from './settings';

/** Not at work though nobody turned it off. */
export const isAway = (a: Agent) => !a.turned_off && ['silent', 'outdated', 'never'].includes(a.state);

/** 2 silent; of several reasons, 2 not at work. */
export const awayWord = (away: readonly Agent[]) =>
  `${away.length} ${away.every((a) => a.state === 'silent') ? 'silent' : 'not at work'}`;

/** What the section is marked with: those that should be at work and are not, else how many there are. */
export function agentsMark(all: readonly Agent[] | undefined): Mark | undefined {
  if (!all?.length) return undefined;
  const away = all.filter(isAway);
  if (!away.length) return { text: String(all.length), plain: true };
  return { text: awayWord(away), bad: true };
}
