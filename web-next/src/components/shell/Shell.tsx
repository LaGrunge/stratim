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
import { useEffect, useState, type ReactNode } from 'react';
import { Link, useRouterState } from '@tanstack/react-router';
import { Icon } from '../glyphs';
import { useLiveState, useLost, useNotLive } from '../../lib/live/useLive';
import { useMe, useMyAvatar, typing } from '../../lib/hooks';
import { ROUTER_BASE } from '../../lib/base';
import { useRailCounts } from './railCounts';
import { ScopeSwitch } from './ScopeSwitch';
import { ThemeList, ThemeMenu } from './ThemeMenu';
import { Avatar } from '../avatar';
import { Close, Sheet } from '../Sheet';
import { useLayout } from '../../lib/layout';
import { setRail, useRail } from '../../lib/prefs';
import { ownSettingsLink } from '../../lib/settingsLinks';
import { COUNTED, currentScreen, IN_BAR, NAV, NavLink, type NavItem } from './nav';
import { lazyPart } from '../lazyPart';
import { SignedOut } from '../SignedOut';
import { Logo } from './Logo';
import { NotLive } from './NotLive';
import { NotSaved } from './NotSaved';
import { TabBar } from './TabBar';
import './Shell.css';

const JumpTo = lazyPart('Jump to could not be opened.', () => import('./JumpTo'), null, true);

export function Shell({ children }: { children: ReactNode }) {
  const live = useLiveState();
  const notLive = useNotLive();
  const me = useMe();
  const avatar = useMyAvatar();
  const narrow = useRail() === 'narrow';
  const [jump, setJump] = useState(false);
  const [menu, setMenu] = useState(false);
  const shut = () => setMenu(false);
  const layout = useLayout();
  const phone = layout === 'phone';
  // turned on its side it has the rail: the menu does not come back by itself
  if (menu && !phone) setMenu(false);
  const lost = useLost() && phone;
  const current = useRouterState({ select: (s) => currentScreen(s.location.pathname, ROUTER_BASE) });
  const counts = useRailCounts();
  // a finger does not reach a button before it presses it
  useEffect(() => {
    if (menu) ThemeList.ahead();
  }, [menu]);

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

  // a phone has the first ones in its bar
  const screens = NAV.slice(phone ? IN_BAR : 0, -1);
  const link = (n: NavItem) => {
    const { of, tone, title } = COUNTED[n.to] ?? {};
    const c = of && counts[of];
    return (
      <NavLink
        key={n.to}
        item={n}
        on={n.to === current}
        onClick={shut}
        title={narrow ? n.label : undefined}
        // without its label a count alone would name it
        aria-label={narrow ? [n.label, c || ''].join(' ').trim() : undefined}
      >
        <Icon name={n.icon} />
        <span className="lbl">{n.label}</span>
        {!!c && (
          <span className={'n' + tone} title={title}>
            {of === 'red' && <i />}
            {c}
          </span>
        )}
      </NavLink>
    );
  };
  const toggle = narrow ? 'Widen the rail' : 'Narrow the rail';
  const rail = (
    <>
      <div className="brand">
        <Logo />
        <span className="lbl">Stratim</span>
        <span className={'live ' + live} title={'Event stream: ' + live} data-testid="live">
          <i />
          <span className="lbl">{lost || live === 'down' ? 'offline' : notLive ? 'not live' : live}</span>
        </span>
        {phone && <Close first onClick={shut} />}
      </div>
      <button
        className="cmd"
        type="button"
        onClick={() => {
          setMenu(false);
          setJump(true);
        }}
        aria-keyshortcuts="Control+K /"
        aria-label="Jump to…"
        title={narrow ? 'Jump to… (Ctrl K)' : undefined}
        data-testid="jump"
      >
        <Icon name="search" size={15} />
        <span className="lbl">Jump to…</span>
        <kbd className="lbl">Ctrl K</kbd>
      </button>
      <nav aria-label="Main">{screens.map(link)}</nav>
      <div className="bot">
        <nav aria-label="Settings">{NAV.slice(-1).map(link)}</nav>
        <ScopeSwitch />
        <div className="me">
          {me && (
            <Link {...ownSettingsLink('you')} aria-label={me} title="Your settings" onClick={shut}>
              <Avatar login={me} me={me} src={avatar} />
              <span className="login lbl">{me}</span>
            </Link>
          )}
          <ThemeMenu />
          <button
            type="button"
            className="btn sm icon quiet rail-toggle"
            title={toggle}
            aria-label={toggle}
            aria-pressed={narrow}
            onClick={() => setRail(narrow ? 'wide' : 'narrow')}
            data-testid="rail-toggle"
          >
            <Icon name="collapse" />
          </button>
        </div>
      </div>
    </>
  );

  return (
    <div className="app">
      {!phone && <aside className="rail">{rail}</aside>}
      <main className="page">
        {lost && (
          <p className="off" role="status">
            <Icon name="x" size={14} />
            <span>
              <b>No connection.</b> The page may be out of date.
            </span>
          </p>
        )}
        {!!notLive && <NotLive error={notLive} />}
        <NotSaved />
        <SignedOut />
        {children}
      </main>
      {phone && <TabBar current={current} counts={counts} menu={menu} onMenu={() => setMenu(true)} />}
      {menu && (
        <Sheet className="rail" aria-label="Menu" onClose={shut}>
          {rail}
        </Sheet>
      )}
      {jump && (
        <JumpTo
          onClose={() => {
            setJump(false);
            // Safari has given the focus of the menu it is opened from to nothing
            if (phone) document.querySelector<HTMLElement>('.tabbar button')?.focus();
          }}
        />
      )}
    </div>
  );
}
