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

import type { ReactNode } from 'react';
import './charts.css';

/** What a day, a bar or a cell tells beside the pointer: a head, and lines of a name and a value, or words. */
export function Tip({
  x,
  y,
  head,
  lines,
  children,
}: {
  x: number;
  y: number;
  head: string;
  lines?: readonly (readonly [string, string])[];
  children?: ReactNode;
}) {
  return (
    <div className="dc-tip" aria-hidden="true" style={{ left: Math.min(window.innerWidth - 250, x + 14), top: y + 14 }}>
      <div className="hd">{head}</div>
      {lines?.map(([name, v]) => (
        <div key={name}>
          <span className="nm">{name}</span>
          <b>{v}</b>
        </div>
      ))}
      {children && <div>{children}</div>}
    </div>
  );
}
