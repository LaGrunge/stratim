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

// The filter of the reports by days: how many.
import { Icon } from '../glyphs';
import { Pop } from '../Sheet';
import { Trigger } from './Trigger';
import { menuKeys, useFocusBack } from '../../lib/focus';
import { usePopover } from '../../lib/hooks';
import { DEFAULT_DAYS, PERIODS } from '../../lib/model/reportQuery';

export function Period({ days, onChange }: { days: number; onChange: (days: number | undefined) => void }) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const button = useFocusBack(open);
  return (
    <div className="pop-anchor" ref={ref} onKeyDown={menuKeys}>
      <Trigger
        label="Last"
        icon="cal"
        shown={`${days} days`}
        isSet={days !== DEFAULT_DAYS}
        open={open}
        onClick={() => setOpen(!open)}
        btnRef={button}
      />
      {open && (
        <Pop onClose={() => setOpen(false)} role="dialog" name="Period">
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
                {d} days <span className="i3 fb-note">{d / 7} weeks</span>
              </span>
              {d === days && <Icon name="check" size={14} />}
            </button>
          ))}
        </Pop>
      )}
    </div>
  );
}
