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

// The four themes: two dark, two light, a cold and a warm of each.
import { Icon } from '../glyphs';
import { Pop } from '../Sheet';
import { usePopover } from '../../lib/hooks';
import { setTheme, THEME_LABEL, THEMES, useTheme, type Theme } from '../../lib/prefs';
import { APP_BASE } from '../../lib/base';

/** The swatch of a theme: its ground and its accent. */
const SWATCH: Record<Theme, [string, string]> = {
  graphite: ['#17171f', '#71bae9'],
  espresso: ['#1f1a16', '#6cb5c2'],
  porcelain: ['#ffffff', '#297ab6'],
  linen: ['#fffdf9', '#04798d'],
};

export function ThemeMenu() {
  const theme = useTheme();
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  return (
    <div className="pop-anchor theme-anchor" ref={ref}>
      <button
        type="button"
        className="btn sm icon quiet"
        title="Theme"
        aria-label="Theme"
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <Icon name="theme" />
      </button>
      {open && (
        <Pop className="up end" onClose={() => setOpen(false)} role="menu" name="Theme">
          <div className="pop-h">Theme</div>
          {THEMES.map((t) => (
            <button
              key={t}
              type="button"
              role="menuitemradio"
              aria-checked={t === theme}
              className={'pop-i theme-i' + (t === theme ? ' on' : '')}
              onClick={() => setTheme(t)}
            >
              <span
                className="sw"
                style={{ background: SWATCH[t][0], ['--dot' as string]: SWATCH[t][1] }}
                aria-hidden="true"
              />
              <span className="pop-t">{THEME_LABEL[t]}</span>
              {t === theme && <Icon name="check" size={14} />}
            </button>
          ))}
          <div className="pop-sep" role="separator" />
          <a role="menuitem" className="pop-i" href={APP_BASE + 'legacy/'} data-testid="old-ui">
            <span className="pop-t">Open the old UI</span>
            <Icon name="ext" size={14} />
          </a>
        </Pop>
      )}
    </div>
  );
}
