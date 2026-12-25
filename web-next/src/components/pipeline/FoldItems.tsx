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

// What the menu of a step has for the groups of its log.
import type { RefObject } from 'react';
import { setFolding, useFolding } from '../../lib/prefs';
import { Icon } from '../glyphs';
import type { LogHandle } from './LogView';

/** `view` is the log on screen: of one without groups there is nothing. */
export function FoldItems({ view, close }: { view: RefObject<LogHandle | null>; close: () => void }) {
  const on = useFolding();
  const all = view.current?.foldAll;
  if (!all) return null;
  const item = (label: string, shut: boolean) => (
    <button
      type="button"
      role="menuitem"
      className="pop-i"
      onClick={() => {
        all(shut);
        close();
      }}
    >
      <span className="pop-t">{label}</span>
    </button>
  );
  return (
    <>
      <button
        type="button"
        role="menuitemcheckbox"
        className="pop-i"
        aria-checked={on}
        onClick={() => setFolding(!on)}
        data-testid="fold-commands"
      >
        <span className="pop-t">Fold commands</span>
        {on && <Icon name="check" size={14} />}
      </button>
      {item('Fold all', true)}
      {item('Unfold all', false)}
    </>
  );
}
