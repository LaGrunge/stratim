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

import type { stripBars } from '../../lib/model/strip';
import { clock, STATUS_WORD } from '../../lib/model/words';
import { BottomTip } from '../BottomTip';
import { Glyph, Icon } from '../glyphs';

/** The run of a strip a finger is on: the ones beside it, and the way to it. */
export default function RunTip({
  bar: { run, kind },
  before,
  after,
  onTell,
  onOpen,
}: {
  bar: ReturnType<typeof stripBars>[number];
  before: number | undefined;
  after: number | undefined;
  /** another run, by its id, or none */
  onTell: (id: number | undefined) => void;
  onOpen: (number: number) => void;
}) {
  const step = (label: string, id: number | undefined) => (
    <button
      type="button"
      className="btn icon quiet"
      aria-label={label}
      disabled={id === undefined}
      onClick={() => onTell(id)}
    >
      <Icon name="chev-r" />
    </button>
  );
  return (
    <BottomTip onClose={onTell as () => void}>
      <Glyph kind={kind} size={16} />
      <div className="x" role="status">
        <b>
          #{run.number} {(STATUS_WORD[kind] ?? run.status).toLowerCase()}
          {run.duration_s ? ' · ' + clock(run.duration_s) : ''}
        </b>
        <span>{run.cause_title ?? run.title}</span>
      </div>
      {step('The run before', before)}
      {step('The run after', after)}
      <button
        type="button"
        className="btn"
        onClick={() => {
          // not left over the page while the pipeline is read
          onTell(undefined);
          onOpen(run.number);
        }}
      >
        Open
      </button>
    </BottomTip>
  );
}
