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

// The repositories in scope: what a list shows when its URL names none.
import { useState } from 'react';
import { Icon } from '../glyphs';
import { usePopover } from '../../lib/hooks';
import { setScope, useScope } from '../../lib/prefs';
import { REPO_RE } from '../../lib/model/pipelines';
import { repoTag } from '../../lib/model/pipeline';

export function ScopeSwitch() {
  const scope = useScope();
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const [text, setText] = useState('');
  const add = () => {
    const v = text.trim();
    if (!REPO_RE.test(v)) return;
    setScope([...scope, v]);
    setText('');
  };
  const label = scope.length ? scope.map(repoTag).join(' + ') : 'No repositories';
  return (
    <div className="pop-anchor" ref={ref}>
      <button
        type="button"
        className="scope"
        title="Repositories in scope"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <Icon name="repo" />
        <span>{label}</span>
        <Icon name="chev-d" size={12} />
      </button>
      {open && (
        <div className="pop up" role="dialog" aria-label="Repositories in scope">
          <div className="pop-h">Repositories in scope</div>
          {scope.map((r) => (
            <div key={r} className="pop-i">
              <span className="tag">{repoTag(r)}</span>
              <span className="pop-t">{r}</span>
              <button
                type="button"
                className="btn sm icon quiet"
                aria-label={'Remove ' + r}
                onClick={() => setScope(scope.filter((x) => x !== r))}
              >
                <Icon name="x" size={14} />
              </button>
            </div>
          ))}
          <form
            className="pop-add"
            onSubmit={(e) => {
              e.preventDefault();
              add();
            }}
          >
            <input
              value={text}
              onChange={(e) => setText(e.target.value)}
              placeholder="owner/name"
              aria-label="Add a repository"
              spellCheck={false}
            />
            <button type="submit" className="btn sm mv" disabled={!REPO_RE.test(text.trim())}>
              Add
            </button>
          </form>
        </div>
      )}
    </div>
  );
}
