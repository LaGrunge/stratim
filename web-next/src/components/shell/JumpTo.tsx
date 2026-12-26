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

// Jump to (Ctrl K or /): the screens, the repositories of the user, those in scope
// first, the settings, and, for a number, that pipeline of each in scope. A setting
// that several places have asks for one of them: a second step in the same field.
import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
  type ReactNode,
} from 'react';
import { useQuery } from '@tanstack/react-query';
import { useNavigate, useRouter, useRouterState } from '@tanstack/react-router';
import { Icon } from '../glyphs';
import { NAV } from './nav';
import { Close } from '../Sheet';
import { useLayout } from '../../lib/layout';
import { MOST_REPOS, q } from '../../lib/api/client';
import { settingsQ } from '../../lib/api/settings';
import { useWhoami } from '../../lib/hooks';
import { useScope } from '../../lib/scope';
import { ignoreSecondClick } from '../../lib/secondClick';
import { useBackCloses } from '../../lib/sheets';
import { findRepos } from '../../lib/model/findRepos';
import { openPlace, type SettingsPlace } from '../../lib/model/settingsPlaces';
import {
  calledOf,
  choicesOf,
  findSettings,
  inOrder,
  placeOf,
  type Around,
  type Found,
  type Rights,
} from '../../lib/model/settingsSearch';
import { isBeside } from '../../lib/settingsLinks';
import { hiddenIn, placeLink } from '../../lib/settingsPlace';
import { choiceRows, iconOf, pipelineRows, repoRows, Row, screenRows, settingRow, type Rows } from './jumpRows';
import './JumpTo.css';

/** So many settings are shown, and one more if it is the last. */
const SHOWN = 6;

/** After the first row has become another by itself, a press is for the one that was there. */
const PRESS_MS = 300;

/** The step that asks for the place of a setting. */
interface Step {
  of: Found;
  /** what was typed to find it, and the row it was on: Back leads there */
  was: string;
  on: string;
}

const NOTHING = 'Nothing here by that name.';
const READS = 'Reading the settings…';
const LOST = 'The settings could not be read, so none are found.';

const askOf = ({ levels }: Found, short: boolean) =>
  !levels.includes('you')
    ? 'Which repository?'
    : short
      ? 'Which repository, or whose?'
      : levels.includes('server')
        ? 'Which repository, yours or the server’s?'
        : 'Which repository, or yours?';

export default function JumpTo({ onClose }: { onClose: () => void }) {
  /** the place whose page is open: of a repository any page */
  const here = useRouterState({
    select: (s) => openPlace(s.matches.at(-1) as unknown as Parameters<typeof openPlace>[0]),
    structuralSharing: true,
  });
  const navigate = useNavigate();
  const router = useRouter();
  const phone = useLayout() === 'phone';
  const onSettings = useRouterState({ select: (s) => /\/settings\b/.test(s.location.pathname) });
  const scope = useScope().repos;
  // read as it opens the first time, not with the page: what is found without them is there meanwhile
  const all = useQuery({ ...q.allRepos(), retry: false });
  const schema = useQuery(settingsQ.schema());
  const orgs = useQuery({ ...settingsQ.orgs(), retry: false });
  const user = useWhoami(true)?.user;

  const [text, setText] = useState('');
  /** the key of the row that was chosen by a key or the pointer; none: the first one, whichever that is by now */
  const [on, setOn] = useState<string>();
  /** the settings beyond the first ones are shown too */
  const [more, setMore] = useState(false);
  const [step, setStep] = useState<Step>();
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);

  /** what had the focus, to give it back when nothing is chosen */
  const from = useRef<Element>(null);
  useEffect(() => {
    from.current ??= document.activeElement;
    input.current?.focus();
  }, []);
  const close = () => {
    onClose();
    if (from.current instanceof HTMLElement) from.current.focus();
  };
  const back = () => {
    if (!step) return;
    setText(step.was);
    setOn(step.on);
    setStep(undefined);
    input.current?.focus();
  };
  // where a click has brought other rows, or the page, the second of two is not for them
  useLayoutEffect(() => ignoreSecondClick, [step, more]);
  useBackCloses(close, phone);
  useBackCloses(back, phone && !!step);

  const typed = text.trim();
  /** the number of a pipeline is typed, which no other repository is asked for */
  const number = step ? undefined : /^#?(\d{1,9})$/.exec(typed)?.[1];
  const mine = all.data?.items;
  /** the server lists no more than the newest */
  const whole = !!mine && mine.length < MOST_REPOS;
  const known = new Map<string, Rights | undefined>([
    ...(mine ?? []).map((r) => ['repo:' + r.full_name, r.rights] as const),
    ...(orgs.data?.items ?? []).map((o) => ['org:' + o.name, o.rights] as const),
  ]);
  const around: Around = {
    here,
    hidden: hiddenIn(here),
    scope,
    repos: [...new Set([...scope, ...(mine ?? []).map((r) => r.full_name)])],
    orgs: orgs.data?.items,
    rights: ({ level, name, forge }) => (forge ? undefined : known.get(level + ':' + name)),
  };

  const leave = (go: () => unknown) => () => {
    onClose();
    void go();
  };
  const lead = (f: Found, to: SettingsPlace) =>
    leave(() => {
      const link = placeLink(to, f.section, f.of && f.key);
      // asked for again where it is shown: no other entry in the history
      const replace = router.buildLocation(link).href === router.latestLocation.href;
      return navigate({ ...link, replace, hashScrollIntoView: false, state: { asked: Date.now() } });
    });

  let rows: Rows[];
  /** of the rows the one the cursor begins at */
  let first = 0;
  let left = 0;
  /** the settings that are not shown yet */
  let over = 0;
  if (step) {
    const of = choicesOf(step.of, typed, around, { mine, whole });
    rows = choiceRows(of.choices, { typed, user, phone, go: (to) => lead(step.of, to)() });
    // while the repositories are read it is at none, rather than at an organization
    first = of.first < 0 && !all.isPending ? 0 : of.first;
    left = of.more;
  } else if (number) {
    rows = [
      pipelineRows(scope, number, (params) => leave(() => navigate({ to: '/r/$owner/$repo/p/$number', params }))()),
    ];
  } else {
    const t = typed.toLowerCase();
    const found = findRepos(typed, scope, mine, whole);
    left = found.more;
    const settings = findSettings(schema.data ?? {}, typed, around.repos, !!user?.admin).flatMap((f) => {
      const to = placeOf(f, around);
      if (!to) return [];
      const ask = () => {
        setStep({ of: f, was: text, on: 's:' + f.key });
        setText(f.repo.join(' '));
        setOn(undefined);
      };
      return settingRow(f, to, {
        typed,
        here,
        called: (r) => calledOf(r, around),
        phone,
        go: to === 'ask' ? ask : lead(f, to),
      });
    });
    const shown = more || settings.length <= SHOWN + 1 ? settings : settings.slice(0, SHOWN);
    over = settings.length - shown.length;
    if (over)
      shown.push({
        key: 'more',
        label: `${over} more`,
        icon: 'chev-d',
        className: 'mo',
        go: () => {
          setMore(true);
          setOn(settings[SHOWN]!.key);
        },
      });
    const ofSettings = { title: 'Settings', items: shown, atWord: true };
    const others = [
      screenRows(
        NAV.filter(({ label }) => label.toLowerCase().includes(t) || (t.length > 2 && 'screens'.startsWith(t))),
        t,
        (to) => leave(() => (to === '/settings' && isBeside()) || navigate({ to }))(),
      ),
      repoRows(found.repos, t, phone, (r) => leave(() => navigate({ to: '/pipelines', search: { repo: [r] } }))()),
    ];
    rows = inOrder(onSettings ? [ofSettings, ...others] : [...others, ofSettings]);
  }
  const entries = rows.flatMap((g) => g.items);
  const at = entries.findIndex((e) => e.key === on);
  const cur = at < 0 ? Math.min(first, entries.length - 1) : at;
  const chosen = entries[cur]?.key;
  const drawn = useRef({ chosen, text, step, at: -PRESS_MS });
  useLayoutEffect(() => {
    const was = drawn.current;
    const itself = !on && !!was.chosen && was.chosen !== chosen && was.text === text && was.step === step;
    drawn.current = { chosen, text, step, at: itself ? performance.now() : was.at };
  }, [chosen, text, step, on]);

  const idOf = (i: number) => `jump-${i}`;
  const seen = () => {
    const row = cur > 0 && document.getElementById(idOf(cur));
    if (row) row.scrollIntoView({ block: 'nearest' });
    else list.current?.scrollTo(0, 0);
  };
  /** the last scroll was asked for by a key, not by the pointer */
  const byKey = useRef(false);
  useLayoutEffect(() => {
    if (byKey.current) seen();
    byKey.current = false;
  }, [cur]);
  useLayoutEffect(seen, [step, text]);
  /** more is below: the end of the list fades */
  const fade = () => {
    const l = list.current!;
    l.classList.toggle('long', l.scrollHeight - l.scrollTop - l.clientHeight > 2);
  };
  useLayoutEffect(fade);

  const onKeyDown = (e: KeyboardEvent) => {
    const inField = e.target === input.current;
    if (e.key === 'Escape' || (e.key === 'Backspace' && step && !text && inField)) {
      e.stopPropagation();
      if (step) back();
      else close();
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      const to = entries[cur + (e.key === 'ArrowDown' ? 1 : -1)];
      byKey.current = !!to;
      if (to) setOn(to.key);
    } else if (e.key === 'Enter' && inField) {
      // one that is held has done its part
      if (!e.repeat && performance.now() - drawn.current.at >= PRESS_MS) entries[cur]?.go();
    } else return;
    e.preventDefault();
  };

  /** where the pointer is: rows that come or scroll under it are not chosen by that */
  const rests = useRef<[number, number]>(undefined);
  const isMove = ({ clientX, clientY }: PointerEvent) =>
    !!rests.current && (rests.current[0] !== clientX || rests.current[1] !== clientY);

  const ask = step && askOf(step.of, phone);
  const unread = !!typed && !step && !number && !schema.data;
  const reads = unread && schema.isFetching;
  const lost = unread && !schema.isFetching;
  const none = !entries.length && (number || !(all.isPending || reads));
  /** said under what is found: that it may not be all */
  const notes: ReactNode[] = number
    ? []
    : [
        left
          ? `${left} more ${left === 1 ? 'repository' : 'repositories'}: type more of the name.`
          : all.isPending
            ? 'Reading your other repositories…'
            : !mine
              ? 'Your other repositories could not be read.'
              : !whole &&
                typed &&
                `Only your ${MOST_REPOS} newest repositories are searched: type owner/name for another.`,
        step?.of.levels.includes('org') && orgs.isError && 'Your organizations could not be read.',
        reads && READS,
        lost && (
          <>
            {LOST}{' '}
            <button
              type="button"
              className="lnk"
              onClick={() => void schema.refetch().then(() => input.current?.focus())}
            >
              Try again
            </button>
          </>
        ),
      ];
  const count = entries.length - (over && 1) + over + left;
  const said = [
    step && `${step.of.title}. ${ask}`,
    none ? NOTHING : count && (step ? `${count} to pick` : typed && `${count} found.`),
    reads && READS,
    lost && LOST,
  ];

  const asked = step && (
    <>
      <button type="button" className="jump-b" aria-label="Back" onClick={back}>
        <Icon name="chev-r" size={16} />
      </button>
      <span className="jump-c">
        <Icon name={iconOf(step.of)} size={14} />
        <b>{step.of.title}</b>
        {phone && step.of.of && <small>{step.of.of}</small>}
      </span>
    </>
  );
  let i = 0;
  return (
    <div
      className="jump-veil"
      onPointerMove={(e) => (rests.current = [e.clientX, e.clientY])}
      onPointerDown={(e) => e.target === e.currentTarget && close()}
    >
      <div className="jump" role="dialog" aria-label="Jump to" aria-modal="true" onKeyDown={onKeyDown}>
        {phone && step && (
          <div className="jump-in top">
            {asked}
            <Close onClick={close} />
          </div>
        )}
        <div className={'jump-in' + (step ? ' asks' : '')}>
          {!phone && asked}
          {(phone || !step) && <Icon name="search" size={16} />}
          <input
            ref={input}
            value={text}
            placeholder={
              ask ??
              (phone
                ? 'Screen, repository, setting or number'
                : 'Jump to a screen, a repository, a setting, or a pipeline number…')
            }
            role="combobox"
            aria-label={ask ?? 'Jump to'}
            aria-autocomplete="list"
            aria-expanded="true"
            aria-controls="jump-list"
            aria-activedescendant={chosen && idOf(cur)}
            spellCheck={false}
            autoComplete="off"
            onChange={(e) => {
              setText(e.target.value);
              setOn(undefined);
              if (!step) setMore(false);
            }}
          />
          {!phone && <kbd>Esc</kbd>}
          {!phone && step && <span className="jump-e">back</span>}
          {phone && !step && <Close onClick={close} />}
        </div>
        <p className="vh" role="status">
          {said.filter(Boolean).join(' ')}
        </p>
        <div className="jump-l" ref={list} onScroll={fade}>
          {/* a press in it leaves the focus in the field */}
          <div role="listbox" id="jump-list" aria-label={ask ?? 'Places'} onMouseDown={(e) => e.preventDefault()}>
            {rows.map(({ title, items }) => (
              <div key={title || items[0]?.key} role={title ? 'group' : 'none'} aria-label={title || undefined}>
                {title && (
                  <p className="hd" aria-hidden="true">
                    {title}
                  </p>
                )}
                {items.map((e) => {
                  const n = i++;
                  return (
                    <Row key={e.key} entry={e} id={idOf(n)} on={n === cur} onPoint={(p) => isMove(p) && setOn(e.key)} />
                  );
                })}
              </div>
            ))}
          </div>
          {none && (
            <p className="none">
              <b>{NOTHING}</b>
              {!step && !number && <small>Secrets, crons, agents and users are not searched by name.</small>}
            </p>
          )}
          {notes.map(
            (note, n) =>
              note && (
                <p key={n} className="none">
                  {note}
                </p>
              ),
          )}
        </div>
      </div>
    </div>
  );
}
