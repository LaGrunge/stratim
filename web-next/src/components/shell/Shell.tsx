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

// The frame of every page: the left rail (the live state, Jump to, the
// screens, the repositories in scope, the user and the theme) and the main
// column.
import { lazy, Suspense, useEffect, useState, type ReactNode } from 'react';
import { Link, useRouterState } from '@tanstack/react-router';
import { Icon, type IconName } from '../glyphs';
import { useLiveState } from '../../lib/live/useLive';
import { useMe, typing } from '../../lib/hooks';
import { APP_BASE } from '../../lib/base';
import { ScopeSwitch } from './ScopeSwitch';
import { ThemeMenu } from './ThemeMenu';
import './Shell.css';

const JumpTo = lazy(() => import('./JumpTo'));

export interface NavItem {
  to: string;
  label: string;
  icon: IconName;
}

/** The screens, in the rail's order (UI-DECISIONS §1); only Pipelines is built in U1. */
export const NAV: NavItem[] = [
  { to: '/actions', label: 'Actions', icon: 'actions' },
  { to: '/pulls', label: 'Pull requests', icon: 'pr' },
  { to: '/main', label: 'Main', icon: 'main' },
  { to: '/pipelines', label: 'Pipelines', icon: 'pipes' },
  { to: '/flakes', label: 'Flakes', icon: 'flakes' },
  { to: '/stats', label: 'Stats', icon: 'stats' },
  { to: '/team', label: 'Team', icon: 'team' },
];

/** A link to a screen: Pipelines by its route, the others through /$section. */
export function NavLink({
  item,
  on,
  children,
  className,
  onClick,
}: {
  item: NavItem;
  on?: boolean;
  children: ReactNode;
  className?: string;
  onClick?: () => void;
}) {
  const cls = [className, on ? 'on' : ''].filter(Boolean).join(' ') || undefined;
  const common = { className: cls, 'aria-current': on ? ('page' as const) : undefined, onClick };
  if (item.to === '/pipelines')
    return (
      <Link to="/pipelines" {...common}>
        {children}
      </Link>
    );
  return (
    <Link to="/$section" params={{ section: item.to.slice(1) }} preload={false} {...common}>
      {children}
    </Link>
  );
}

function initials(login: string | undefined): string {
  if (!login) return '';
  const parts = login.split(/[^A-Za-z0-9]+|(?<=[a-z])(?=[A-Z])/).filter(Boolean);
  const two = parts.length > 1 ? parts[0]![0]! + parts[1]![0]! : login.slice(0, 2);
  return two.toUpperCase();
}

export function Shell({ children }: { children: ReactNode }) {
  const live = useLiveState();
  const me = useMe();
  const [jump, setJump] = useState(false);
  const path = useRouterState({ select: (s) => s.location.pathname });
  // the pipeline page belongs to Pipelines
  const current = path.includes('/r/') ? '/pipelines' : '/' + (path.split('/').filter(Boolean).at(-1) ?? '');

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        setJump(true);
        return;
      }
      if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey || typing(e)) return;
      // a page may take / for itself (the grep box of a step): asked once the event went through
      setTimeout(() => {
        if (!e.defaultPrevented) setJump(true);
      }, 0);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  return (
    <div className="app">
      <aside className="rail">
        <div className="brand">
          <img src={APP_BASE + 'logo.svg'} width={30} height={30} alt="" />
          <span>Stratim</span>
          <span className={'live ' + live} title={'Event stream: ' + live} data-testid="live">
            <i />
            {live === 'live' ? 'live' : live === 'down' ? 'offline' : 'connecting'}
          </span>
        </div>
        <button className="cmd" type="button" onClick={() => setJump(true)} aria-keyshortcuts="Control+K /">
          <Icon name="search" size={15} />
          <span>Jump to…</span>
          <kbd>Ctrl K</kbd>
        </button>
        <nav aria-label="Main">
          {NAV.map((n) => (
            <NavLink key={n.to} item={n} on={n.to === current}>
              <Icon name={n.icon} />
              {n.label}
            </NavLink>
          ))}
        </nav>
        <div className="bot">
          <ScopeSwitch />
          <div className="me">
            <span className="av" aria-hidden="true">
              {initials(me)}
            </span>
            <span className="login">{me ?? ''}</span>
            <ThemeMenu />
          </div>
        </div>
      </aside>
      <main className="page">{children}</main>
      {jump && (
        <Suspense fallback={null}>
          <JumpTo onClose={() => setJump(false)} />
        </Suspense>
      )}
    </div>
  );
}
