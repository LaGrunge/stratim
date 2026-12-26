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

// The person in the middle: to the left what is theirs to move, to the right
// whom they wait for. You first, the others by name: a place says nothing of
// how much there is to do.
import { memo, type ReactNode } from 'react';
import type { PullView } from '../../lib/api/types';
import { nobodyWhy, type Person } from '../../lib/model/team';
import { waitedFor } from '../../lib/model/teamRows';
import { Icon } from '../glyphs';
import { Details, PullsDetails } from './Details';
import { Face, Hole } from '../Names';
import { BOTS, Dots, Name, NOBODY, Token, WaitToken, type ViewProps } from './parts';

/** From here on one number stands for the rest of them. */
const SHOWN = 4;

export function People({ people, found, bots, nobody, open, sel, onOpen, unread, whole, onWhole }: ViewProps) {
  const lines = { whole, onWhole };
  const row = (key: string) => ({ id: key, open: open === key, sel: sel === key, onOpen });
  return (
    <div className="tbl">
      <div className="rw cols" aria-hidden="true">
        <span className="lh">Their move</span>
        <span className="ph">
          Person<span>, A to Z</span>
        </span>
        <span>They wait for</span>
        <span />
      </div>
      <div role="list" aria-label="People">
        {people
          .filter((p) => found(p.key))
          .map((p) => (
            <PersonRow
              key={p.key}
              p={p}
              {...row(p.key)}
              at={open === p.key ? sel : undefined}
              whole={whole && open === p.key}
              onWhole={onWhole}
              unread={unread}
            />
          ))}
        <Pulls {...row(BOTS)} at={sel} {...lines} pulls={bots} name="Opened by bots">
          anyone can take them
        </Pulls>
        <Pulls {...row(NOBODY)} at={sel} {...lines} pulls={nobody} name="Nobody’s move">
          {[...new Set(nobody.map(nobodyWhy))].slice(0, 2).join(' · ')}
        </Pulls>
      </div>
    </div>
  );
}

/** Drawn again when it or its person changed: one that opens is not to draw the others. */
const PersonRow = memo(function PersonRow({
  p,
  at,
  unread,
  whole,
  onWhole,
  ...row
}: {
  p: Person;
  id: string;
  open: boolean;
  sel: boolean;
  onOpen: (key: string) => void;
  /** the line the cursor is on */
  at: string | undefined;
  unread: boolean;
  whole: boolean;
  onWhole: (button: Element) => void;
}) {
  return (
    <Row
      {...row}
      name={p.login}
      who={
        <>
          <Face login={p.login} size={36} />
          <span className="x">
            <span className="n1">
              <Name login={p.login} queue />
            </span>
            <Dots pulls={p.pulls} />
          </span>
        </>
      }
      left={<Left p={p} unread={unread} />}
      right={<Right p={p} />}
    >
      <Details p={p} sel={at} unread={unread} whole={whole} onWhole={onWhole} />
    </Row>
  );
});

function Row({
  id,
  open,
  sel,
  onOpen,
  name,
  who,
  left,
  right,
  children,
}: {
  id: string;
  open: boolean;
  sel: boolean;
  onOpen: (key: string) => void;
  name: string;
  who: ReactNode;
  left?: ReactNode;
  right: ReactNode;
  children: ReactNode;
}) {
  return (
    <div role="listitem" className={'it' + (open ? ' open' : '') + (sel ? ' sel' : '')} data-person={id}>
      <div className="rw" onClick={() => onOpen(id)}>
        <div className="pn">{who}</div>
        <div className="lf">{left}</div>
        <div className="rt">{right}</div>
        <button type="button" className="xp" aria-label={`Details of ${name}`} aria-expanded={open}>
          <Icon name="chev-d" />
        </button>
      </div>
      {open && children}
    </div>
  );
}

function Left({ p, unread }: { p: Person; unread: boolean }) {
  const slot = (s: string) => p.moves.filter((m) => m.slot === s);
  const own = p.moves.filter((m) => m.slot !== 'review');
  if (!p.moves.length) return unread ? <span className="unk">reviews not read yet</span> : null;
  return (
    <>
      <span className="vh">Their move: </span>
      {unread ? <span className="unk">reviews not read yet</span> : <Token moves={slot('review')} />}
      <Token moves={slot('fix')} own="ow" />
      <Token moves={slot('sort')} own="ow" />
      <Token moves={slot('merge')} own="ow" />
      <Token moves={own} own="all" />
    </>
  );
}

function Right({ p }: { p: Person }) {
  const all = waitedFor(p);
  if (!all.length) return null;
  const more = (from: number) => all.length > from && <span className={'mo from' + from}>+{all.length - from}</span>;
  return (
    <>
      <span className="vh">They wait for: </span>
      {all.slice(0, SHOWN).map((g, i) => (
        <WaitToken key={g.key} g={g} n={i + 1} />
      ))}
      {/* as many as the window has room for */}
      {more(2)}
      {more(3)}
      {more(SHOWN)}
    </>
  );
}

/** A row of pull requests that are of no person. */
function Pulls({
  pulls,
  at,
  whole,
  onWhole,
  children,
  ...row
}: {
  id: string;
  open: boolean;
  sel: boolean;
  onOpen: (key: string) => void;
  name: string;
  pulls: readonly PullView[];
  /** the line the cursor is on */
  at: string | undefined;
  whole: boolean;
  onWhole: (button: Element) => void;
  children: ReactNode;
}) {
  if (!pulls.length) return null;
  return (
    <Row
      {...row}
      who={
        <>
          <Hole size={36} />
          <span className="x">
            <span className="n1 i2">
              <span className="nm">{row.name}</span>
            </span>
            <Dots pulls={pulls} />
          </span>
        </>
      }
      right={<span className="q">{children}</span>}
    >
      <PullsDetails of={row.id} pulls={pulls} sel={at} whole={whole} onWhole={onWhole} />
    </Row>
  );
}
