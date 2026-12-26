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

// Changes of settings that were on their way when their page was left: one that
// fails is told over the page that is open then, as nothing else is there to tell it.

import type { Level } from './model/settings';

export interface Lost {
  at: Level;
  /** of the repository or the organization, else whose they are */
  name: string;
  /** the id of the forge of the organization, when it is another than the user's */
  forge?: number;
  section: string;
  /** the key of the setting; none of several */
  key?: string;
  title: string;
  /** what did not happen, as a sentence, where nothing is set: “x was not turned off.” */
  what?: string;
  /** no: there was no answer, and nothing could be read since */
  known: boolean;
  why: string;
}

let lost: readonly Lost[] = [];
const heard = new Set<() => void>();
const set = (to: readonly Lost[]) => {
  lost = to;
  heard.forEach((on) => on());
};

export const lostNow = () => lost;
export const onLost = (on: () => void) => {
  heard.add(on);
  return () => void heard.delete(on);
};
export const tellLost = (one: Lost) => set([...lost, one]);
export const forget = (one: Lost) => set(lost.filter((l) => l !== one));
