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

// What a viewer chooses for themselves: the theme and the repositories in
// scope. Kept in localStorage, which may be missing (a private window,
// blocked site data): then the choice lasts for the tab.
import { useSyncExternalStore } from 'react';
import { getLayout, onLayout } from './layout';
import { parseRepos } from './model/repos';

export const THEMES = ['graphite', 'espresso', 'porcelain', 'linen'] as const;
export type Theme = (typeof THEMES)[number];
export const THEME_LABEL: Record<Theme, string> = {
  graphite: 'Graphite',
  espresso: 'Espresso',
  porcelain: 'Porcelain',
  linen: 'Linen',
};

export function load(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}
export function save(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {
    // no storage: the choice lasts for the tab
  }
}

/** A value with listeners, for useSyncExternalStore. */
function store<T>(initial: T) {
  let value = initial;
  const listeners = new Set<() => void>();
  return {
    get: () => value,
    set(v: T) {
      value = v;
      listeners.forEach((l) => l());
    },
    subscribe(l: () => void) {
      listeners.add(l);
      return () => listeners.delete(l);
    },
  };
}

/** The groups of a log are folded unless the viewer chose another. */
const folding = store(load('stratim.fold') !== 'off');

export function setFolding(on: boolean) {
  save('stratim.fold', on ? 'on' : 'off');
  folding.set(on);
}
export const useFolding = () => useSyncExternalStore(folding.subscribe, folding.get);

const isTheme = (t: unknown): t is Theme => (THEMES as readonly unknown[]).includes(t);

/** Graphite unless the viewer chose another (index.html applies it before the first paint). */
const theme = store<Theme>(
  isTheme(document.documentElement.dataset.theme) ? document.documentElement.dataset.theme : 'graphite',
);

export function setTheme(t: Theme) {
  document.documentElement.dataset.theme = t;
  save('stratim.theme', t);
  theme.set(t);
}
export const useTheme = () => useSyncExternalStore(theme.subscribe, theme.get);

/**
 * The rail at its full width with labels, or narrow: icons only. The choice
 * is kept, for where there is one: a tablet has room for the narrow one only,
 * and a phone has the menu in its place, with labels. index.html applies it
 * before the first paint.
 */
export type Rail = 'wide' | 'narrow';
let chosenRail: Rail = load('stratim.rail') === 'narrow' ? 'narrow' : 'wide';
const railNow = (): Rail => ({ phone: 'wide', tablet: 'narrow', wide: chosenRail })[getLayout()] as Rail;
const rail = store<Rail>(railNow());

function applyRail() {
  const r = railNow();
  if (r === 'narrow') document.documentElement.dataset.rail = 'narrow';
  else delete document.documentElement.dataset.rail;
  rail.set(r);
}
applyRail();
onLayout(applyRail);

export function setRail(r: Rail) {
  chosenRail = r;
  save('stratim.rail', r);
  applyRail();
}
export const useRail = () => useSyncExternalStore(rail.subscribe, rail.get);

/** Where the time goes (Stats) as a map; the list unless the viewer chose it. */
const statsMap = store(load('stratim.stats') === 'map');
export function setStatsMap(on: boolean) {
  save('stratim.stats', on ? 'map' : 'list');
  statsMap.set(on);
}
export const getStatsMap = statsMap.get;
export const useStatsMap = () => useSyncExternalStore(statsMap.subscribe, statsMap.get, statsMap.get);

function remove(key: string) {
  try {
    localStorage.removeItem(key);
  } catch {
    // no storage: nothing kept
  }
}

/**
 * The repositories the viewer chose for a list whose URL names none, or null:
 * none chosen, the list then shows the user's own (lib/scope.ts).
 */
const initial = parseRepos(load('stratim.scope'));
const chosen = store<string[] | null>(initial.length ? initial : null);

/** Chooses the repositories in scope, MAX_REPOS at most; none (or null) goes back to the user's own. */
export function setScope(repos: readonly string[] | null) {
  const v = parseRepos((repos ?? []).join(','));
  if (v.length) save('stratim.scope', v.join(','));
  else remove('stratim.scope');
  chosen.set(v.length ? v : null);
}
export const getChosenScope = chosen.get;
export const useChosenScope = () => useSyncExternalStore(chosen.subscribe, chosen.get);
