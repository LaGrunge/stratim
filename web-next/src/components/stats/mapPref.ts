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

// Where the time goes as a map; the list unless the viewer chose it. Apart from
// prefs.ts, which every page loads.
import { useSyncExternalStore } from 'react';
import { load, save, store } from '../../lib/prefs';

const statsMap = store(load('stratim.stats') === 'map');
export function setStatsMap(on: boolean) {
  save('stratim.stats', on ? 'map' : 'list');
  statsMap.set(on);
}
export const getStatsMap = statsMap.get;
export const useStatsMap = () => useSyncExternalStore(statsMap.subscribe, statsMap.get, statsMap.get);
