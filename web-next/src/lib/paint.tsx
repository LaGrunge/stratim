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
// it; of a line with none, the words of a result. The log view, the cause card
// and the Tests tab paint lines alike.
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

/** The text from one place to another in the colors of its spans. */
function colored(text: string, spans: LogLine['s'], from = 0, to = text.length): React.ReactNode[] {
  const out: React.ReactNode[] = [];
  for (const [a, b, s] of spans ?? []) {
    const end = Math.min(b, to);
    if (end <= from) continue;
    if (a >= to) break;
    const start = Math.max(a, from);
    out.push(
      text.slice(from, start),
      <span key={start} className={look(s)}>
        {text.slice(start, end)}
      </span>,
    );
    from = end;
  }
  out.push(text.slice(from, to));
  return out;
}

export function paint({ text, s }: Pick<LogLine, 'text' | 's'>, match?: Matcher): React.ReactNode {
  const m = match?.(text);
  if (m)
    return (
      <>
        {colored(text, s, 0, m[0])}
        <mark>{text.slice(m[0], m[1])}</mark>
        {colored(text, s, m[1])}
      </>
    );
  if (s) return colored(text, s);
  // of a line its tool left without a color, the result alone
  const f = FAIL.exec(text);
  const r = f ?? PASS.exec(text);
  if (!r) return text;
  return (
    <>
      {text.slice(0, r.index)}
      <span className={f ? 'f' : 'p'}>{r[0]}</span>
      {text.slice(r.index + r[0].length)}
    </>
  );
}
