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
import { REPO_RE } from './model/pipelines';

export const THEMES = ['graphite', 'espresso', 'porcelain', 'linen'] as const;
export type Theme = (typeof THEMES)[number];
export const THEME_LABEL: Record<Theme, string> = {
  graphite: 'Graphite',
  espresso: 'Espresso',
  porcelain: 'Porcelain',
  linen: 'Linen',
};

function load(key: string): string | null {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}
function save(key: string, value: string) {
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

/** The repositories a list shows when its URL names none: VITE_DEFAULT_REPO (comma-separated) until chosen. */
export function parseRepos(s: string | null | undefined): string[] {
  return [...new Set((s ?? '').split(',').map((x) => x.trim()))].filter((x) => REPO_RE.test(x)).sort();
}
const scope = store<string[]>(parseRepos(load('stratim.scope') ?? import.meta.env.VITE_DEFAULT_REPO));

export function setScope(repos: readonly string[]) {
  const v = parseRepos(repos.join(','));
  save('stratim.scope', v.join(','));
  scope.set(v);
}
export const getScope = scope.get;
export const useScope = () => useSyncExternalStore(scope.subscribe, scope.get);
