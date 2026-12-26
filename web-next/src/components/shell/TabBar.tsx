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

import { Icon } from '../glyphs';
import { COUNTED, IN_BAR, NAV, NavLink } from './nav';
import type { RailCounts } from './railCounts';

/** The screens of a phone, at the thumb. */
export function TabBar({
  current,
  counts,
  menu,
  onMenu,
}: {
  current: string;
  counts: RailCounts;
  menu: boolean;
  onMenu: () => void;
}) {
  // one's own settings are under it too
  const more = !current || NAV.findIndex((n) => n.to === current) >= IN_BAR;
  return (
    <nav className="tabbar" aria-label="Screens">
      {NAV.slice(0, IN_BAR).map((n) => {
        const { of, word, tone } = COUNTED[n.to] ?? {};
        const c = of && counts[of];
        return (
          <NavLink key={n.to} item={n} on={n.to === current} aria-label={c ? `${n.label}, ${c} ${word}` : undefined}>
            <span className="i">
              <Icon name={n.icon} size={20} />
              {!!c && <span className={'n' + tone}>{c > 99 ? '99+' : c}</span>}
            </span>
            <span className="t">{n.label}</span>
          </NavLink>
        );
      })}
      <button
        type="button"
        className={more ? 'on' : undefined}
        aria-haspopup="dialog"
        aria-expanded={menu}
        onClick={(e) => {
          // Safari gives a button it is pressed on no focus: there is none to come back to
          e.currentTarget.focus();
          onMenu();
        }}
      >
        <span className="i">
          <Icon name="more" size={20} />
        </span>
        <span className="t">More</span>
      </button>
    </nav>
  );
}
