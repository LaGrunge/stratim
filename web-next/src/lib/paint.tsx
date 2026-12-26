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

// The text of a log line painted: a match marked, over the colors its tool gave
// it; of a line with none, the words of a result; and its addresses as links.
// The log view, the cause card and the Tests tab paint lines alike.
import { Fragment } from 'react';
import type React from 'react';
import type { LogLine } from './api/types';

/** Where a search matches a line: [from, to), or undefined. */
export type Matcher = (text: string) => [number, number] | undefined;

/** The words of a result, where a tool writes them: `[ pass ]`, `FAILED` first in a line, `file:1:2: error:`. */
const PASS = /\[ (pass|ok|OK) \]/;
const FAIL =
  /\[ fail \]|\[ +FAILED +\]|^FAILED\b|^(mysqltest: )?Result (content|length) mismatch|(?<=^|: )(fatal )?([Ee]rror|ERROR):(?=\s|$)/;

/** The classes of a style, whose bits the API tells (LogWindowLine): c0–c16, b0–b8, bo, di and un. */
const look = (s: number) =>
  `c${s & 31} b${(s >> 5) & 15}` + (s & 512 ? ' bo' : '') + (s & 1024 ? ' di' : '') + (s & 2048 ? ' un' : '');

/** Draws the text from one place to another in the colors of its spans, onward from what it drew before. */
function painter(text: string, spans: LogLine['s'] = []) {
  let i = 0;
  return (from = 0, to = text.length): React.ReactNode[] => {
    const out: React.ReactNode[] = [];
    for (; from < to && i < spans.length; i++) {
      const [a, b, s] = spans[i]!;
      if (b <= from) continue;
      if (a >= to) break;
      const start = Math.max(a, from);
      const end = Math.min(b, to);
      out.push(
        text.slice(from, start),
        <span key={start} className={look(s)}>
          {text.slice(start, end)}
        </span>,
      );
      from = end;
      // the rest of it is drawn next
      if (b > to) break;
    }
    out.push(text.slice(from, to));
    return out;
  };
}

/**
 * An address, up to what cannot be in one or is mostly around it, or to the next one of a list
 * or of a Markdown link; one inside of another, as an archive has them, is a part of it.
 */
const URLS = /\bhttps?:\/\/[\p{L}\p{N}[](?:(?![,;|()[\]]{1,3}https?:\/\/)[^\s<>"'`\\|“”„«»‘’…])*/giu;
const CLOSES: Record<string, string> = { ')': '(', ']': '[', '}': '{' };

/** Where the address that begins there ends: without the punctuation after it, and a bracket that was opened before it. */
function endOf(url: string): number {
  let end = url.length;
  /** closing brackets more than there are of the opening ones; once for each kind: an address may be long */
  const more: Record<string, number> = {};
  for (; end > 0; end--) {
    const c = url[end - 1]!;
    if ('.,;:!?*'.includes(c)) continue;
    const open = CLOSES[c];
    if (!open) break;
    more[c] ??= url.split(c).length - url.split(open).length;
    if (more[c]-- <= 0) break;
  }
  return end;
}

// Text is not selected from inside of a link in Chrome and Safari: while the mouse is down it is none
const onPress = (e: React.PointerEvent<HTMLAnchorElement>) => {
  const a = e.currentTarget;
  const href = a.getAttribute('href');
  // on a Mac Ctrl and a click are the menu, whose link it is
  if (e.button || e.ctrlKey || e.pointerType !== 'mouse' || !href) return;
  a.removeAttribute('href');
  const back = () => {
    // the line may have been drawn with more of it since
    if (!a.hasAttribute('href')) a.setAttribute('href', href);
    removeEventListener('pointerup', back, true);
    removeEventListener('pointercancel', back, true);
  };
  addEventListener('pointerup', back, true);
  addEventListener('pointercancel', back, true);
};
// who selected a part of the address does not open it; the row under it takes no click of it
const onClick = (e: React.MouseEvent) => {
  e.stopPropagation();
  if (e.detail && getSelection()?.isCollapsed === false) e.preventDefault();
};

/** The text drawn by draw, a place at a time, its addresses as links. */
function linked(text: string, draw: (from: number, to: number) => React.ReactNode): React.ReactNode[] {
  const out: React.ReactNode[] = [];
  let from = 0;
  for (const { 0: url, index } of text.matchAll(URLS)) {
    // the line was cut in the middle of it
    if (text[index + url.length] === '…') continue;
    const to = index + endOf(url);
    if (index > from) out.push(<Fragment key={from}>{draw(from, index)}</Fragment>);
    out.push(
      <a
        key={index}
        href={text.slice(index, to)}
        target="_blank"
        rel="noopener noreferrer"
        onPointerDown={onPress}
        onClick={onClick}
      >
        {draw(index, to)}
      </a>,
    );
    from = to;
  }
  if (from < text.length) out.push(<Fragment key={from}>{draw(from, text.length)}</Fragment>);
  return out;
}

/** links: false inside of what is pressed itself. */
export function paint({ text, s }: Pick<LogLine, 'text' | 's'>, match?: Matcher, links = true): React.ReactNode {
  const m = match?.(text);
  // of a line its tool left without a color, the result alone
  const f = m || s ? null : FAIL.exec(text);
  const r = m || s ? null : (f ?? PASS.exec(text));
  // most lines have no address: they are not looked through for one
  const link = links && text.includes('://');
  if (!m && !r && !link && !s) return text;
  const colored = painter(text, s);
  if (!m && !r && !link) return colored();
  const [a, z] = m ?? (r ? [r.index, r.index + r[0].length] : [text.length, text.length]);
  const draw = (from: number, to: number) => {
    const [b, e] = [Math.max(a, from), Math.min(z, to)];
    if (b >= e) return colored(from, to);
    const over = text.slice(b, e);
    return (
      <>
        {colored(from, b)}
        {m ? <mark>{over}</mark> : <span className={f ? 'f' : 'p'}>{over}</span>}
        {colored(e, to)}
      </>
    );
  };
  return link ? linked(text, draw) : draw(0, text.length);
}
