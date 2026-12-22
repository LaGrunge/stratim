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
import { useMe, useMyAvatar, typing } from '../../lib/hooks';
import { APP_BASE, ROUTER_BASE } from '../../lib/base';
import { useRailCounts } from './railCounts';
import { ScopeSwitch } from './ScopeSwitch';
import { ThemeMenu } from './ThemeMenu';
import { Avatar } from '../avatar';
import { setRail, useRail } from '../../lib/prefs';
import './Shell.css';

const JumpTo = lazy(() => import('./JumpTo'));

export interface NavItem {
  to: string;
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
];

/** The screens built so far, by their own routes; the others through /$section. */
const BUILT = ['/', '/pulls', '/main', '/pipelines', '/flakes', '/stats'] as const;
export const isBuilt = (path: string): path is (typeof BUILT)[number] => (BUILT as readonly string[]).includes(path);

/** A link to a screen. */
export function NavLink({
  item,
  on,
  children,
  className,
  onClick,
  title,
  'aria-label': name,
}: {
  item: NavItem;
  on?: boolean;
  children: ReactNode;
  className?: string;
  onClick?: () => void;
  title?: string;
  'aria-label'?: string;
}) {
  const cls = [className, on ? 'on' : ''].filter(Boolean).join(' ') || undefined;
  const common = {
    className: cls,
    'aria-current': on ? ('page' as const) : undefined,
    onClick,
    title,
    'aria-label': name,
  };
  const { to } = item;
  if (isBuilt(to))
    return (
      <Link to={to} {...common}>
        {children}
      </Link>
    );
  return (
    <Link to="/$section" params={{ section: item.to.slice(1) }} preload={false} {...common}>
      {children}
    </Link>
  );
}

/** The screen a path belongs to: a pipeline to Pipelines, a pull request to Pull requests. */
export function currentScreen(path: string, base: string): string {
  const p = path.startsWith(base) ? '/' + path.slice(base.length).replace(/^\/+/, '') : path;
  if (p.includes('/pull/')) return '/pulls';
  if (p.startsWith('/r/')) return '/pipelines';
  return '/' + (p.split('/').filter(Boolean)[0] ?? '');
}

export function Shell({ children }: { children: ReactNode }) {
  const live = useLiveState();
  const me = useMe();
  const avatar = useMyAvatar();
  const narrow = useRail() === 'narrow';
  const [jump, setJump] = useState(false);
  const path = useRouterState({ select: (s) => s.location.pathname });
  const current = currentScreen(path, ROUTER_BASE);
  const counts = useRailCounts();
  const count: Record<string, number> = { '/': counts.moves, '/pulls': counts.open, '/main': counts.red };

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
          <img src={APP_BASE + 'logo.svg'} width={48} height={48} alt="" data-testid="logo" />
          <span className="lbl">Stratim</span>
          <span className={'live ' + live} title={'Event stream: ' + live} data-testid="live">
            <i />
            <span className="lbl">{live === 'live' ? 'live' : live === 'down' ? 'offline' : 'connecting'}</span>
          </span>
        </div>
        <button
          className="cmd"
          type="button"
          onClick={() => setJump(true)}
          aria-keyshortcuts="Control+K /"
          aria-label="Jump to…"
          title={narrow ? 'Jump to… (Ctrl K)' : undefined}
          data-testid="jump"
        >
          <Icon name="search" size={15} />
          <span className="lbl">Jump to…</span>
          <kbd className="lbl">Ctrl K</kbd>
        </button>
        <nav aria-label="Main">
          {NAV.map((n) => (
            <NavLink
              key={n.to}
              item={n}
              on={n.to === current}
              title={narrow ? n.label : undefined}
              // without its label a count alone would name it
              aria-label={narrow ? [n.label, count[n.to] || ''].join(' ').trim() : undefined}
            >
              <Icon name={n.icon} />
              <span className="lbl">{n.label}</span>
              {n.to === '/' && counts.moves > 0 && (
                <span className="n mine" title="Moves that are yours: fix CI, rerun CI">
                  {counts.moves}
                </span>
              )}
              {n.to === '/pulls' && counts.open > 0 && (
                <span className="n" title="Open pull requests, everybody's">
                  {counts.open}
                </span>
              )}
              {n.to === '/main' && counts.red > 0 && (
                <span className="n alert" title="Default branches and crons that are red">
                  <i />
                  {counts.red}
                </span>
              )}
            </NavLink>
          ))}
        </nav>
        <div className="bot">
          <ScopeSwitch />
          <div className="me">
            <Avatar login={me} me={me} src={avatar} />
            <span className="login lbl">{me ?? ''}</span>
            <ThemeMenu />
            <button
              type="button"
              className="btn sm icon quiet rail-toggle"
              title={narrow ? 'Widen the rail' : 'Narrow the rail'}
              aria-label={narrow ? 'Widen the rail' : 'Narrow the rail'}
              aria-pressed={narrow}
              onClick={() => setRail(narrow ? 'wide' : 'narrow')}
              data-testid="rail-toggle"
            >
              <Icon name="collapse" />
            </button>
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
