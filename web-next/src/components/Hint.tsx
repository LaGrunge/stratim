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

import { Icon } from './glyphs';
import { Pop } from './Sheet';
import { usePopover } from '../lib/hooks';
import './Hint.css';

/** The "i" by a heading that opens how its number is counted. end: it opens to the left. */
export function Hint({ id, text, end }: { id: string; text: readonly [string, ...string[]]; end?: boolean }) {
  const { open, setOpen, ref } = usePopover<HTMLSpanElement>();
  const [title, first, ...rest] = text;
  return (
    <span className="how" ref={ref}>
      <button
        type="button"
        aria-label={`How it is counted: ${title}`}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        data-how={id}
      >
        <Icon name="how" size={15} />
      </button>
      {open && (
        <Pop as="span" className={end ? 'end' : undefined} name={title} onClose={() => setOpen(false)} role="note">
          <b>{title}</b>
          <span className="p">{first}</span>
          {rest.map((p) => (
            <span key={p} className="p i3">
              {p}
            </span>
          ))}
        </Pop>
      )}
    </span>
  );
}
