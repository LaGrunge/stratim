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

// The screens, and the links and the counts of them that the rail, the bar of
// a phone and Jump to share.
import type { ReactNode } from 'react';
import { Link } from '@tanstack/react-router';
import type { IconName } from '../glyphs';
import { isBeside } from '../../lib/settingsLinks';
import type { RailCounts } from './railCounts';

export interface NavItem {
  to: '/settings' | '/' | '/pulls' | '/main' | '/pipelines' | '/flakes' | '/stats' | '/team';
  label: string;
  icon: IconName;
}

/** The screens, in the rail's order (UI-DECISIONS §1). Actions is the home page. */
export const NAV: NavItem[] = [
  { to: '/', label: 'Actions', icon: 'actions' },
  { to: '/pulls', label: 'Pull requests', icon: 'pr' },
  { to: '/main', label: 'Main', icon: 'main' },
  { to: '/pipelines', label: 'Pipelines', icon: 'pipes' },
  { to: '/flakes', label: 'Flakes', icon: 'flakes' },
  { to: '/stats', label: 'Stats', icon: 'stats' },
  { to: '/team', label: 'Team', icon: 'team' },
  // the last one, apart from them: at the bottom of the rail
  { to: '/settings', label: 'Settings', icon: 'gear' },
];
/** The bar of a phone has the first ones; the others are under More. */
export const IN_BAR = 4;

/** What is counted of a screen; word: for who does not see the colour. */
export const COUNTED: Record<string, { of: keyof RailCounts; word: string; tone: string; title: string }> = {
  '/': { of: 'moves', word: 'yours', tone: ' mine', title: 'Moves that are yours: fix CI, rerun CI, approve' },
  '/pulls': { of: 'open', word: 'open', tone: '', title: "Open pull requests, everybody's" },
  '/main': { of: 'red', word: 'red', tone: ' alert', title: 'Default branches and crons that are red' },
};

/** A link to a screen. */
export function NavLink({
  item,
  on,
  children,
  onClick,
  title,
  'aria-label': name,
}: {
  item: NavItem;
  on?: boolean;
  children: ReactNode;
  onClick?: () => void;
  title?: string;
  'aria-label'?: string;
}) {
  return (
    <Link
      to={item.to}
      className={on ? 'on' : undefined}
      activeOptions={{ exact: true }}
      aria-current={on ? 'page' : undefined}
      onClick={(e) => {
        onClick?.();
        // the place that is open is what it would lead to: nothing typed there is lost, and Back leads out of them
        if (item.to === '/settings' && isBeside() && !(e.metaKey || e.ctrlKey || e.shiftKey)) e.preventDefault();
      }}
      title={title}
      aria-label={name}
    >
      {children}
    </Link>
  );
}

/** The screen a path belongs to: a pipeline to Pipelines, a pull request to Pull requests. */
export function currentScreen(path: string, base: string): string {
  const p = path.startsWith(base) ? '/' + path.slice(base.length).replace(/^\/+/, '') : path;
  if (p.includes('/pull/')) return '/pulls';
  // one's own are marked at the user
  if (/^\/settings\/you\b/.test(p)) return '';
  // of a repository or an organization
  if (/^\/(r\/[^/]+|o)\/[^/]+\/settings\b/.test(p)) return '/settings';
  if (p.startsWith('/r/')) return '/pipelines';
  return p.replace(/(.)\/.*/, '$1');
}
