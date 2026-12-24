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

// The repositories in scope: what a list shows when its URL names none. The
// user's own (GET /api/v2/repos, read when the switcher opens) until the
// viewer picks some; any other repository can be added by name.
import { useEffect, useState } from 'react';
import { Icon } from '../glyphs';
import { Pop } from '../Sheet';
import { useAfterPaint, usePopover } from '../../lib/hooks';
import { useScope } from '../../lib/scope';
import { repoTag } from '../../lib/model/kind';

/** What it opens has code of its own: read once the page is painted; when that failed, when it is opened. */
let List: typeof import('./ScopeList').default | undefined;
const readList = () => import('./ScopeList').then((m) => void (List = m.default));

export function ScopeSwitch() {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const scope = useScope({ auto: open, list: open });
  const [failed, setFailed] = useState(false);
  const [, setRead] = useState(!!List);
  const painted = useAfterPaint();
  useEffect(() => {
    if (painted && !List) readList().catch(() => {}); // told when it is opened
  }, [painted]);
  useEffect(() => {
    if (!open || List) return;
    let on = true;
    readList().then(
      () => on && setRead(true),
      () => on && setFailed(true),
    );
    return () => {
      on = false;
      setFailed(false);
    };
  }, [open]);
  return (
    <div className="pop-anchor" ref={ref}>
      <button
        type="button"
        className="scope"
        title="Repositories in scope"
        aria-haspopup="dialog"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <Icon name="repo" />
        <span className="lbl t">{scope.auto ? 'My repositories' : scope.repos.map(repoTag).join(' + ')}</span>
        <i className="lbl">
          <Icon name="chev-d" size={12} />
        </i>
      </button>
      {open && (
        <Pop className="up" onClose={() => setOpen(false)} role="dialog" name="Repositories in scope">
          {List ? (
            <List {...scope} />
          ) : (
            <div className="pop-h" role="status">
              {failed ? 'The list could not be loaded. Close it and open it again.' : 'Reading your repositories…'}
            </div>
          )}
        </Pop>
      )}
    </div>
  );
}
