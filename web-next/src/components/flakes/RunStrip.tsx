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

// The last runs of a step: height is duration, color the outcome. One stop
// of the Tab key: Left and Right go over the runs, Enter opens the log.
import { useRef, useState, type KeyboardEvent } from 'react';
import { Link } from '@tanstack/react-router';
import { withModifier } from '../../lib/focus';
import { long } from '../../lib/format';
import { runLink } from '../../lib/links';
import { RUN_SAID, when, type Run, type RunKind } from '../../lib/model/flakes';
import { Tip } from '../charts/Tip';
import { Glyph } from '../glyphs';
import './RunStrip.css';

const H = 40;
/** The lowest bar: a short run still shows its color. */
const LOWEST = 4;

export function RunStrip({ runs, repo }: { runs: readonly Run[]; repo: string }) {
  const box = useRef<HTMLDivElement>(null);
  const [on, setOn] = useState<number>();
  const [tip, setTip] = useState<{ i: number; x: number; y: number }>();
  const most = Math.max(...runs.map((r) => r.seconds ?? 0), 1);
  const stop = Math.min(on ?? runs.length - 1, runs.length - 1);
  const key = (e: KeyboardEvent) => {
    const by = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
    if (!by || withModifier(e)) return;
    e.preventDefault();
    const to = Math.min(runs.length - 1, Math.max(0, stop + by));
    box.current!.querySelectorAll<HTMLElement>('.sb')[to]?.focus();
  };
  const show = (i: number, el: Element) => {
    const r = el.getBoundingClientRect();
    setTip({ i, x: r.right - 8, y: r.bottom - 8 });
  };
  const head = (r: Run) => `#${r.number}, ${when(r.at).join(' ')} UTC`;
  const words = (r: Run) => `${RUN_SAID[r.kind]} in ${long(r.seconds)}${r.deleted ? '; the pipeline was deleted' : ''}`;
  const kinds = new Set<RunKind>(['ok', 'flaky', 'fail', ...runs.map((r) => r.kind)]);
  return (
    <>
      <div
        className="strip runs"
        role="list"
        aria-label="Last runs, the oldest first: Left and Right go over them"
        ref={box}
        onKeyDown={key}
        onPointerLeave={() => setTip(undefined)}
        onBlur={() => setTip(undefined)}
        data-testid="runs"
      >
        {runs.map((r, i) => {
          const at = {
            className: 'sb k-' + r.kind,
            style: { height: Math.max(LOWEST, Math.round(((r.seconds ?? 0) / most) * H)) },
            tabIndex: i === stop ? 0 : -1,
            'aria-label': `${head(r)}: ${words(r)}`,
            onFocus: (e: { currentTarget: Element }) => {
              setOn(i);
              show(i, e.currentTarget);
            },
            onPointerEnter: (e: { currentTarget: Element }) => show(i, e.currentTarget),
          };
          return (
            <span key={r.step} role="listitem">
              {r.deleted ? <span role="img" {...at} /> : <Link {...runLink(repo, r.number, r.step)} {...at} />}
            </span>
          );
        })}
      </div>
      <div className="key">
        {[...kinds].map((k) => (
          <span key={k}>
            <Glyph kind={k} size={10} />
            {RUN_SAID[k]}
          </span>
        ))}
        <em>height is duration</em>
      </div>
      {tip && runs[tip.i] && (
        <Tip x={tip.x} y={tip.y} head={head(runs[tip.i]!)}>
          {words(runs[tip.i]!)}
        </Tip>
      )}
    </>
  );
}
