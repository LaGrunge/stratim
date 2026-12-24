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

// The title of a pull request or a pipeline, and the tickets that it or the
// branch names, as the server found them: links to the tracker, before the
// title and not in the link that it may be itself.
import type { MouseEvent } from 'react';
import { Link, type LinkProps } from '@tanstack/react-router';
import type { PullView, Ticket } from '../lib/api/types';
import { splitTicket } from '../lib/model/words';

type Titled = { title?: string; tickets?: Ticket[] };

/** The title; the key it starts with is not told again when it is among the links before it. */
export function Title({ p }: { p: Titled }) {
  const [key, title] = splitTicket(p.title);
  return (
    <>
      {key && !p.tickets?.some((t) => t.key === key) && <span className="k">{key} </span>}
      {title}
    </>
  );
}

const Key = ({ t, cls }: { t: Ticket; cls?: string }) => (
  <a className={cls} href={t.url} target="_blank" rel="noopener noreferrer">
    {t.key}
  </a>
);

export function Tickets({ of = [] }: { of: Ticket[] | undefined }) {
  if (!of.length) return null;
  return (
    <span className="tks">
      {of.map((t) => (
        <Key key={t.key} t={t} />
      ))}
    </span>
  );
}

const Rest = ({ of, cls }: { of: Ticket[]; cls: string }) =>
  of.length > 0 && (
    <span className={cls} title={of.map((t) => t.key).join('\n')}>
      +{of.length}
    </span>
  );

/** Two tickets of a row, one where it is narrow, and how many more: the page of its pull request tells them all. */
function RowTickets({ of }: { of: Ticket[] }) {
  const [first, second] = of;
  if (!first) return null;
  return (
    <span className="tks">
      <Key t={first} />
      {second && <Key t={second} cls="wide" />}
      <Rest of={of.slice(2)} cls="wide" />
      <Rest of={of.slice(1)} cls="slim" />
    </span>
  );
}

/** The title of a row, the link that the row is (openRow); by: what tells more of it, by id. */
export function PullTitle({ p, to, id, by }: { p: PullView; to: LinkProps; id?: string; by?: string }) {
  return (
    <>
      <RowTickets of={p.tickets ?? []} />
      <Link {...to} className="tt ph-clamp" id={id} title={p.title} aria-describedby={by}>
        <Title p={p} />
      </Link>
    </>
  );
}

/** A click on a row is one on its title, with the keys held; its links and buttons do their own. */
export function openRow(e: MouseEvent<HTMLElement>): void {
  if ((e.target as HTMLElement).closest('a,button')) return;
  // an event is what another is made of, with its keys
  e.currentTarget.querySelector('.tt')?.dispatchEvent(new window.MouseEvent('click', e.nativeEvent));
}
