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

// The two menus of the statistics: the period and the repositories.
import { Icon } from '../glyphs';
import { Trigger } from '../filters/Trigger';
import { usePopover } from '../../lib/hooks';
import { MAX_REPOS } from '../../lib/model/pipelines';
import { reposShown } from '../../lib/model/stats';
import { DEFAULT_DAYS, PERIODS } from '../../lib/model/statsQuery';
import { useScope } from '../../lib/scope';

export function Period({ days, onChange }: { days: number; onChange: (days: number | undefined) => void }) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  return (
    <div className="pop-anchor" ref={ref}>
      <Trigger
        label="Last"
        icon="cal"
        shown={`${days} days`}
        isSet={days !== DEFAULT_DAYS}
        open={open}
        onClick={() => setOpen(!open)}
      />
      {open && (
        <div className="pop" role="dialog" aria-label="Period">
          {PERIODS.map((d) => (
            <button
              key={d}
              type="button"
              role="menuitemradio"
              aria-checked={d === days}
              className={'pop-i' + (d === days ? ' on' : '')}
              onClick={() => {
                onChange(d === DEFAULT_DAYS ? undefined : d);
                setOpen(false);
              }}
            >
              <span className="pop-t">
                {d} days <span className="i3">{d / 7} weeks</span>
              </span>
              {d === days && <Icon name="check" size={14} />}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

export function Repos({
  value,
  shown,
  onChange,
}: {
  /** those the URL names; none: those in scope */
  value: readonly string[] | undefined;
  /** the repositories the answer is of */
  shown: readonly string[];
  onChange: (repo: string[] | undefined) => void;
}) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  // the user's are read once the menu is open: the answer needs no list of them
  const { repos: scope } = useScope({ auto: open });
  const chosen = new Set(value);
  const options = [...new Set([...scope, ...shown, ...chosen])].sort();
  const toggle = (repo: string) => {
    const next = new Set(chosen);
    if (!next.delete(repo)) next.add(repo);
    onChange(next.size ? [...next].sort() : undefined);
  };
  return (
    <div className="pop-anchor" ref={ref}>
      <Trigger
        label="Repo"
        icon="repo"
        shown={reposShown(value ?? shown)}
        isSet={!!value}
        open={open}
        onClick={() => setOpen(!open)}
      />
      {open && (
        <div className="pop" role="dialog" aria-label="Repositories">
          <button
            type="button"
            role="menuitemradio"
            aria-checked={!value}
            className={'pop-i' + (value ? '' : ' on')}
            onClick={() => onChange(undefined)}
          >
            <span className="pop-t">All in scope</span>
            {!value && <Icon name="check" size={14} />}
          </button>
          {options.map((repo) => (
            <button
              key={repo}
              type="button"
              role="menuitemcheckbox"
              aria-checked={chosen.has(repo)}
              className={'pop-i' + (chosen.has(repo) ? ' on' : '')}
              disabled={!chosen.has(repo) && chosen.size >= MAX_REPOS}
              onClick={() => toggle(repo)}
            >
              <span className="pop-t">{repo}</span>
              {chosen.has(repo) && <Icon name="check" size={14} />}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
