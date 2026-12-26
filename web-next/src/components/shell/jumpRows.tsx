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

// The rows of Jump to: what each says, by what was found (lib/model/settingsSearch.ts).
import type { PointerEvent, ReactNode } from 'react';
import type { Whoami } from '../../lib/api/types';
import { repoName } from '../../lib/model/kind';
import { repoParams } from '../../lib/model/pipelines';
import type { SettingsPlace } from '../../lib/model/settingsPlaces';
import { atWord, marked, type Choice, type Found } from '../../lib/model/settingsSearch';
import { Avatar } from '../avatar';
import { Icon, type IconName } from '../glyphs';
import type { NavItem } from './nav';

export interface Entry {
  key: string;
  label: ReactNode;
  /** under the label, on a phone */
  sub?: ReactNode;
  /** beside it: the word it was found by */
  why?: ReactNode;
  /** at the right */
  hint?: ReactNode;
  icon?: IconName;
  /** in place of an icon */
  sign?: ReactNode;
  className?: string;
  /** another step follows */
  asks?: boolean;
  go: () => void;
}

export interface Rows {
  /** none: they stand by themselves */
  title?: string;
  items: Entry[];
  atWord: boolean;
}

const Marked = ({ text, typed, any }: { text: string; typed: string; any?: boolean }) =>
  marked(text, typed, any).map((part, i) => (i % 2 ? <mark key={i}>{part}</mark> : part));

const ownerOf = (repo: string) => repo.slice(0, repo.lastIndexOf('/'));

/** typed: it is marked in the row. */
export function screenRows(items: readonly NavItem[], typed: string, go: (to: NavItem['to']) => void): Rows {
  return {
    title: typed && 'Screens',
    items: items.map(({ to, label, icon }) => ({
      key: to,
      label: <Marked text={label} typed={typed} any />,
      hint: typed ? undefined : 'screen',
      icon,
      go: () => go(to),
    })),
    // by the word screen too
    atWord: items.some(({ label }) => atWord(label, typed) || !label.toLowerCase().includes(typed)),
  };
}

export function repoRows(repos: readonly string[], typed: string, phone: boolean, go: (repo: string) => void): Rows {
  return {
    title: typed && 'Repositories',
    items: repos.map((r) => ({
      key: 'repo:' + r,
      label: <Marked text={phone ? repoName(r) : r} typed={typed} any />,
      sub: phone && <Marked text={ownerOf(r)} typed={typed} any />,
      hint: 'pipelines',
      icon: 'repo',
      go: () => go(r),
    })),
    atWord: repos.some((r) => atWord(r, typed)),
  };
}

export const pipelineRows = (
  repos: readonly string[],
  number: string,
  go: (at: ReturnType<typeof repoParams> & { number: string }) => void,
): Rows => ({
  items: repos.map((r) => ({
    key: 'p:' + r,
    label: `Pipeline #${number}`,
    hint: r,
    icon: 'pipes',
    go: () => go({ ...repoParams(r), number }),
  })),
  atWord: true,
});

/** What a repository is called in a row. */
type Called = (repo: string) => string;

/** What a setting is of: Builds of this repository. */
function Whose({
  found: f,
  to,
  here,
  called,
}: {
  found: Found;
  to: SettingsPlace | 'ask';
  here?: SettingsPlace;
  called: Called;
}) {
  if (to !== 'ask' && to.level === 'you') return 'Your settings';
  if (to !== 'ask' && to.level === 'server') return 'Server';
  return (
    <>
      {f.of ?? 'section'} of{' '}
      {to === 'ask' ? (
        `a repository${f.levels.includes('you') ? ', or yours' : ''}`
      ) : to === here ? (
        `this ${to.level === 'repo' ? 'repository' : 'organization'}`
      ) : (
        <b>
          <Marked text={called(to.name)} typed={f.repo.join(' ')} any />
        </b>
      )}
    </>
  );
}

/** Under a title: whose it is and why, in one line; the reason alone where they have no room. */
const Both = ({ why, whose }: { why: ReactNode; whose: ReactNode }) => (
  <span className="jb">
    <span>{why}</span> <span>{whose}, </span>
  </span>
);

export const iconOf = (f: Found): IconName => (f.of ? 'gear' : 'list');

export function settingRow(
  f: Found,
  to: SettingsPlace | 'ask',
  {
    typed,
    here,
    called,
    phone,
    go,
  }: { typed: string; here?: SettingsPlace; called: Called; phone: boolean; go: () => void },
): Entry {
  const why = f.why && (
    <>
      matches <Marked text={f.why} typed={typed} />
    </>
  );
  const whose = <Whose found={f} to={to} here={here} called={called} />;
  return {
    key: 's:' + f.key,
    label: <Marked text={f.title} typed={typed} />,
    icon: iconOf(f),
    asks: to === 'ask',
    go,
    ...(phone ? { sub: why ? <Both why={why} whose={whose} /> : whose } : { why, hint: whose }),
  };
}

/** The places of a setting, those of an organization under its name. */
export function choiceRows(
  choices: readonly Choice[],
  { typed, user, phone, go }: { typed: string; user: Whoami['user']; phone: boolean; go: (to: SettingsPlace) => void },
): Rows[] {
  const rows: Rows[] = [];
  const mark = (text: string) => <Marked text={text} typed={typed} any />;
  const tells = (more: ReactNode) => (phone ? { sub: more } : { hint: more });
  const row = ({ to: { level, name }, under }: Choice): Omit<Entry, 'key' | 'go'> => {
    if (level === 'server') return { label: 'Server', icon: 'grid' };
    if (level === 'org') return { label: mark(name), icon: 'team', ...tells('default for its repositories') };
    if (level === 'repo')
      return under
        ? { label: mark(repoName(name)), className: 'in' }
        : { label: mark(repoName(name)), icon: 'repo', ...tells(mark(ownerOf(name))) };
    const login = user?.login ?? '?';
    return { label: 'Your settings', sign: <Avatar login={login} me={login} src={user?.avatar_url} size={16} /> };
  };
  for (const choice of choices) {
    const { to, under } = choice;
    const title = under && `Repositories of ${under}`;
    if (rows.at(-1)?.title !== title || !rows.length) rows.push({ title, items: [], atWord: true });
    rows.at(-1)!.items.push({ ...row(choice), key: `${to.level}:${to.name}`, go: () => go(to) });
  }
  return rows;
}

export function Row({
  entry: e,
  id,
  on,
  onPoint,
}: {
  entry: Entry;
  id: string;
  on: boolean;
  onPoint: (e: PointerEvent) => void;
}) {
  return (
    <div
      id={id}
      role="option"
      aria-selected={on}
      className={['jump-r', e.className, on && 'on'].filter(Boolean).join(' ')}
      onPointerMove={onPoint}
      onClick={e.go}
    >
      {e.sign ?? (e.icon && <Icon name={e.icon} />)}
      <span className="jl">
        {e.label}
        {e.sub && <small> {e.sub}</small>}
      </span>
      {e.why && <span className="jw"> {e.why}</span>}
      {e.hint && <span className="jh"> {e.hint}</span>}
      {e.asks && (
        <>
          <span className="vh">asks which repository</span>
          <Icon name="chev-r" size={14} />
        </>
      )}
    </div>
  );
}
