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

// The button of the themes. What it opens has code of its own, read as the button is reached.
import { Icon } from '../glyphs';
import { lazyPart } from '../lazyPart';
import { usePopover } from '../../lib/hooks';

export const ThemeList = lazyPart('The themes could not be opened.', () => import('./ThemeList'), null, true);

export function ThemeMenu() {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  return (
    <div className="pop-anchor theme-anchor" ref={ref} onPointerEnter={ThemeList.ahead} onFocus={ThemeList.ahead}>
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
      {open && <ThemeList onClose={() => setOpen(false)} />}
    </div>
  );
}
