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

// What both views of Team are made of: a person, how long something waits, and
// moves and waits in a few words.
import { createContext, useContext, useMemo, useRef, type ReactNode } from 'react';
import type { PullView } from '../../lib/api/types';
import { count } from '../../lib/format';
import { kindOf, type Kind } from '../../lib/model/kind';
import {
  isLate,
  longWait,
  moveOf,
  oldest,
  personKey,
  phrase,
  type Move,
  type Person,
  type Stand,
  type Wait,
  type WaitGroup,
} from '../../lib/model/team';
import { keepLast } from '../../lib/model/places';
import { mixed, moveLines, pullsOf, whatOf } from '../../lib/model/teamRows';
import { shortAge } from '../../lib/time';
import { Avatar } from '../avatar';
import { Glyph, Icon, type IconName } from '../glyphs';

/** The rows that are of no person. */
export const BOTS = '*bots';
export const NOBODY = '*nobody';

/** What every part of the screen is drawn with. */
export interface Told {
  me: string | undefined;
  now: number;
  /** how many seconds is not too long yet */
  after: number | undefined;
  /** the pictures by login: who is asked for a review is told with less than a person is */
  person: (login: string) => Person | undefined;
}
export const TeamContext = createContext<Told>({ me: undefined, now: 0, after: undefined, person: () => undefined });
export const useTold = () => useContext(TeamContext);

/** The picture of somebody whose name stands beside it. */
export function Face({ login, size }: { login: string; size: number }) {
  const { me, person } = useTold();
  return (
    <span className="face" aria-hidden="true">
      <Avatar login={login} me={me} size={size} src={person(login)?.avatar} />
    </span>
  );
}

/** In place of a picture where there is no person. */
export function Hole({ size = 28, icon = 'more' }: { size?: number; icon?: IconName }) {
  return (
    <span className="hole" style={{ width: size, height: size }} aria-hidden="true">
      <Icon name={icon} size={size > 24 ? 14 : 12} />
    </span>
  );
}

/** The login; the user's own by the word for it. */
export function useName(): (login: string) => string {
  const { me } = useTold();
  return (login) => (me && personKey(login) === personKey(me) ? 'you' : login);
}

export function Names({ logins, size = 16 }: { logins: readonly string[]; size?: number }) {
  const name = useName();
  return logins.map((l) => (
    <span key={l} className="nmi">
      <Face login={l} size={size} />
      <span title={l}>{name(l)}</span>
    </span>
  ));
}

/** The name of a person, and that it is the user. */
export function Name({ login }: { login: string }) {
  const { me } = useTold();
  return (
    <>
      <span className="nm" title={login}>
        {login}
      </span>
      {me && personKey(login) === personKey(me) && <span className="you">you</span>}
    </>
  );
}

/** How long it waits; one that waits too long is marked. */
export function Age({ since, long, id }: { since: string | undefined; long: boolean; id?: string }) {
  const { now } = useTold();
  return (
    <span id={id} className={'age' + (long ? ' long' : '')} title={long ? 'waits too long' : undefined}>
      {shortAge(since, now)}
    </span>
  );
}

const ORDER: Kind[] = ['fail', 'killed', 'run', 'pend', 'skip', 'unknown', 'flaky', 'ok'];
const ciOf = (p: PullView): Kind => (p.head ? kindOf(p.head.status) : 'skip');

/** The open pull requests as what CI says of each, the failed first. */
export function Dots({ pulls, max = 8 }: { pulls: readonly PullView[]; max?: number }) {
  if (!pulls.length) return <span className="no">no open PRs</span>;
  const kinds = pulls.map(ciOf).sort((a, b) => ORDER.indexOf(a) - ORDER.indexOf(b));
  const bad = kinds.filter((k) => k === 'fail').length;
  const says = count(pulls.length, 'open pull request') + (bad ? `, ${bad} with failed CI` : '');
  return (
    <span className="dots" role="img" aria-label={says} title={says}>
      {kinds.slice(0, max).map((k, i) => (
        <Glyph key={i} kind={k} size={12} />
      ))}
      {pulls.length > max && <span className="n">+{pulls.length - max}</span>}
    </span>
  );
}

const uniq = (all: readonly string[]) => [...new Set(all)];

export const useLate = () => {
  const { now, after } = useTold();
  return {
    /** a move or a wait */
    is: (x: Stand) => isLate(x, now, after),
    /** of a pull request what waits too long, else its move */
    pull: (p: PullView): { m: Move; long: boolean } => {
      const m = longWait(p, now, after);
      return { m: m ?? moveOf(p), long: !!m };
    },
  };
};

/** The moves of one kind: how many, who waits for them, and since when the oldest. */
export function Token({ moves, own }: { moves: readonly Move[]; own?: string }) {
  const late = useLate();
  if (!moves.length) return null;
  const o = oldest(moves, late.is);
  const who = moves[0]!.slot === 'review' ? uniq(moves.map((m) => m.p.author ?? '').filter(Boolean)) : [];
  const tones = uniq(moves.map((m) => m.tone));
  return (
    <span className={`tk mv-${moves[0]!.tone}${own ? ' ' + own : ''}`}>
      <span className="l">
        {(own === 'all' ? tones : tones.slice(0, 1)).map((t) => (
          <i key={t} className={'sq mv-' + t} />
        ))}
        {own === 'all' ? mixed(moves) : phrase(moves)}
      </span>
      <span className="u">
        {who.length > 0 && (
          <span className="pile">
            {who.slice(0, 3).map((w) => (
              <Face key={w} login={w} size={18} />
            ))}
          </span>
        )}
        <Age since={o.since} long={late.is(o)} />
      </span>
    </span>
  );
}

const HOLES: Record<string, { icon: ReactNode; label: string; what: (n: number) => string }> = {
  ci: { icon: <Glyph kind="run" size={12} />, label: 'CI', what: (n) => count(n, 'run') },
  admin: {
    icon: <Icon name="check" size={13} />,
    label: 'an admin',
    what: (n) => (n > 1 ? `${n} to approve` : 'to approve'),
  },
  unread: { icon: <Icon name="clock" size={13} />, label: 'not known yet', what: (n) => count(n, 'PR') },
  nobody: { icon: <Icon name="more" size={13} />, label: 'nobody', what: (n) => count(n, 'PR') },
};

/** One they wait for: who, for what, and since when. */
export function WaitToken({ g, n }: { g: WaitGroup; n: number }) {
  const late = useLate();
  const name = useName();
  const o = oldest(g.waits, late.is);
  const hole = HOLES[g.kind];
  return (
    <span className={`wt w${n}`}>
      {g.on ? (
        <Face login={g.on.login} size={22} />
      ) : (
        <span className="hole" aria-hidden="true">
          {hole?.icon}
        </span>
      )}
      <span className="x">
        <span className="l" title={g.on?.login}>
          {g.on ? name(g.on.login) : hole?.label}
        </span>
        <span className="u">
          {hole ? hole.what(pullsOf(g.waits)) : whatOf(g.waits)}
          {g.kind !== 'unread' && <Age since={o.since} long={late.is(o)} />}
        </span>
      </span>
    </span>
  );
}

/** Their moves in two short lines. */
export function Moves({ p }: { p: Person }) {
  const late = useLate();
  const lines = moveLines(p.moves);
  const quiet = (icon: ReactNode, text: string) => (
    <span className="mvs">
      <span className="mv i3">
        {icon}
        {text}
      </span>
    </span>
  );
  if (!lines.length) {
    const has = (kind: Wait['kind']) => p.waits.some((w) => w.kind === kind);
    if (has('ci')) return quiet(<Glyph kind="run" size={11} />, 'CI running');
    return quiet(null, has('unread') ? 'not known yet' : has('nobody') ? 'nobody can move it' : 'nothing to do');
  }
  return (
    <span className="mvs">
      {lines.map(({ moves, words }, i) => {
        const o = oldest(moves, late.is);
        return (
          <span key={i} className={'mv mv-' + moves[0]!.tone}>
            <i className="sq" />
            {words}
            <Age since={o.since} long={late.is(o)} />
          </span>
        );
      })}
    </span>
  );
}

/** What is kept (lib/model/places) while somebody points at it or has it open; let go, or asked for others (of), it is as it should be. */
export function useHeld<T>(ideal: T, keep: (kept: T, ideal: T) => T, held: boolean, of?: unknown): T {
  const kept = useRef(ideal);
  const asked = useRef(of);
  kept.current = held && asked.current === of ? keep(kept.current, ideal) : ideal;
  asked.current = of;
  return kept.current;
}

/** What stands at the places kept, also of what is gone. */
export function useLast<T>(places: readonly string[], now: ReadonlyMap<string, T>): ReadonlyMap<string, T> {
  const last = useRef<ReadonlyMap<string, T>>(new Map());
  return useMemo(() => (last.current = keepLast(places, now, last.current)), [places, now]);
}

/** What the views are given. */
export interface ViewProps {
  /** the people in their places */
  people: readonly Person[];
  /** whether the search leaves them */
  found: (key: string) => boolean;
  bots: readonly PullView[];
  nobody: readonly PullView[];
  open: string | undefined;
  /** the row or the line the cursor is on */
  sel: string | undefined;
  onOpen: (key: string) => void;
  /** nothing of any review is known yet */
  unread: boolean;
  /** more than MANY lines of who is open are shown */
  whole: boolean;
  onWhole: (button: Element) => void;
  held: boolean;
}
