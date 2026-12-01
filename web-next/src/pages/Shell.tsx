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

// The frame of every page: the left rail (navigation, live state, theme) and
// the main column.
import { useState, useSyncExternalStore, type ReactNode } from 'react';
import { Icon, type IconName } from '../ui/glyphs';
import { live } from '../live/events';

const NAV: [IconName, string, string][] = [
  ['actions', 'Actions', ''],
  ['pr', 'Pull requests', ''],
  ['main', 'Main', ''],
  ['pipes', 'Pipelines', ''],
  ['flakes', 'Flakes', ''],
  ['stats', 'Stats', ''],
  ['team', 'Team', ''],
];

const THEMES = ['graphite', 'espresso', 'porcelain', 'linen'] as const;

function readTheme(): string {
  return document.documentElement.dataset.theme ?? 'graphite';
}

export function Shell({ children }: { children: ReactNode }) {
  const state = useSyncExternalStore(live.subscribe, live.get);
  const [theme, setTheme] = useState(readTheme);
  const pick = (t: string) => {
    document.documentElement.dataset.theme = t;
    try {
      localStorage.setItem('stratim.theme', t);
    } catch {
      // private window: the theme lasts for the tab only
    }
    setTheme(t);
  };
  return (
    <div className="app">
      <aside className="rail">
        <div className="brand">
          <span>Stratim</span>
          <span className={'live ' + state} title={'Event stream: ' + state}>
            <i />
            {state === 'live' ? 'live' : state === 'down' ? 'offline' : '…'}
          </span>
        </div>
        <div className="cmd">
          <Icon name="search" size={15} />
          <span>Jump to…</span>
          <kbd>Ctrl K</kbd>
        </div>
        <nav aria-label="Main">
          {NAV.map(([icon, label]) => (
            <a
              key={label}
              className={label === 'Pipelines' ? 'on' : undefined}
              href="#"
              onClick={(e) => e.preventDefault()}
            >
              <Icon name={icon} />
              {label}
            </a>
          ))}
        </nav>
        <div className="bot">
          <div className="themes" role="group" aria-label="Theme">
            {THEMES.map((t) => (
              <button key={t} className={t === theme ? 'on' : undefined} onClick={() => pick(t)} title={t}>
                {t.slice(0, 4)}
              </button>
            ))}
          </div>
          <div className="me">
            <span className="av">LF</span>
            <span>leonid</span>
          </div>
        </div>
      </aside>
      <main className="page">{children}</main>
    </div>
  );
}
