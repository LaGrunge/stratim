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

// The places that have settings: where theirs are, and the one that was open last, which "Settings" opens in a
// window with the list of them. Apart from settingsLinks.ts, which every page loads.
import { readPlace, samePlace, type OpenPlace, type SettingsPlace } from './model/settingsPlaces';
import { load, save } from './prefs';
import { orgSettingsLink, settingsLink } from './settingsLinks';

const KEY = 'stratim.settings';

let last = load(KEY);
/** Where "Settings" led just now: nobody asked for that one by its address. */
let led: SettingsPlace | undefined;
/** The repositories that were not there when they were opened: a list read before that has them still. */
const gone = new Set<string>();

export const lastPlace = () => readPlace(last);
/** Of one that is shown. */
export function keepPlace(at: OpenPlace) {
  led = undefined;
  gone.delete(at.name);
  const now = JSON.stringify(at);
  if (now !== last) save(KEY, (last = now));
}
export const leadTo = (at: SettingsPlace) => void (led = at);

/** One that is gone, or is about to be: another is opened then. */
export function forgetPlace(at: SettingsPlace) {
  led = undefined;
  gone.add(at.name);
  if (samePlace(lastPlace(), at)) save(KEY, (last = ''));
}
export const wasLed = (at: SettingsPlace) => samePlace(led, at);
export const isGone = (repo: string) => gone.has(repo);

/** The sections a place does not show to the reader, as its page told last: the search leaves them out too. */
const hidden = new Map<string, readonly string[]>();
const keyOf = ({ level, name }: SettingsPlace) => level + ':' + name;
export const tellHidden = (at: SettingsPlace, sections: readonly string[]) => void hidden.set(keyOf(at), sections);
export const hiddenIn = (at: SettingsPlace | undefined) => (at && hidden.get(keyOf(at))) ?? [];

export const placeLink = ({ level, name, forge }: SettingsPlace, section?: string, setting?: string) =>
  level === 'org' ? orgSettingsLink(name, section, setting, forge) : settingsLink(level, name, section, setting);
