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

// The text of a log line painted: a match marked, MTR's pass and fail, a
// diff's hunks and lines. The log view, the cause card and the Tests tab
// paint lines alike.
import type React from 'react';

/** Where a search matches a line: [from, to), or undefined. */
export type Matcher = (text: string) => [number, number] | undefined;

const PASS = /\[ (pass|ok|OK) \]/;
const FAIL = /\[ (fail|FAILED) \]|\[  FAILED  \]/;

export function paint(text: string, match?: Matcher): React.ReactNode {
  const m = match?.(text);
  if (m)
    return (
      <>
        {text.slice(0, m[0])}
        <mark>{text.slice(m[0], m[1])}</mark>
        {text.slice(m[1])}
      </>
    );
  const f = FAIL.exec(text);
  if (f)
    return (
      <>
        {text.slice(0, f.index)}
        <span className="f">{f[0]}</span>
        {text.slice(f.index + f[0].length)}
      </>
    );
  const p = PASS.exec(text);
  if (p)
    return (
      <>
        {text.slice(0, p.index)}
        <span className="p">{p[0]}</span>
        {text.slice(p.index + p[0].length)}
      </>
    );
  if (text.startsWith('@@')) return <span className="hk">{text}</span>;
  if (text.startsWith('-') && !text.startsWith('---')) return <span className="rm">{text}</span>;
  if (text.startsWith('+') && !text.startsWith('+++')) return <span className="ad">{text}</span>;
  return text;
}
