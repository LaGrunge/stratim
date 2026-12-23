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

export function Tickets({ of = [], most }: { of: Ticket[] | undefined; most?: number }) {
  if (!of.length) return null;
  const rest = most ? of.slice(most) : [];
  return (
    <span className="tks">
      {of.slice(0, most).map((t) => (
        <a key={t.key} href={t.url} target="_blank" rel="noopener noreferrer">
          {t.key}
        </a>
      ))}
      {rest.length > 0 && <span title={rest.map((t) => t.key).join('\n')}>+{rest.length}</span>}
    </span>
  );
}

/** As many tickets as a row tells; the page of its pull request tells them all. */
const IN_ROW = 2;

/** The title of a row, the link that the row is (openRow). */
export function PullTitle({ p, to, id }: { p: PullView; to: LinkProps; id?: string }) {
  return (
    <>
      <Tickets of={p.tickets} most={IN_ROW} />
      <Link {...to} className="tt ph-clamp" id={id} title={p.title}>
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
