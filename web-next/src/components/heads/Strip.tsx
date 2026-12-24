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

import { lazy, memo, Suspense, useRef, useState, type MouseEvent } from 'react';
import { useNavigate } from '@tanstack/react-router';
import { APP_BASE } from '../../lib/base';
import { useLayout } from '../../lib/layout';
import type { RunCell } from '../../lib/api/types';
import { stripBars } from '../../lib/model/strip';
import { clock, STATUS_WORD } from '../../lib/model/words';
import { repoParams } from '../../lib/model/pipelines';

const tip = () => import('./RunTip');
const RunTip = lazy(tip);

/** Which bar of a strip a finger at x means. */
function nearest(strip: Element, x: number): number {
  const off = [...strip.querySelectorAll('a')].map((b) => {
    const { left, right } = b.getBoundingClientRect();
    return Math.abs((left + right) / 2 - x);
  });
  return off.indexOf(Math.min(...off));
}

/**
 * The last runs of a branch or cron, oldest left: a bar per run, its height
 * the run's duration, its colour the status; each a link to its pipeline. In a narrow window
 * the bars are too thin for a finger: a tap tells of the nearest one, and it
 * is opened from there.
 */
export const Strip = memo(function Strip({
  runs,
  repo,
  last,
  height = 26,
  bar,
  missing,
}: {
  runs: readonly RunCell[];
  repo: string;
  last?: number;
  height?: number;
  /** the width of a bar; without it the page's styles give one */
  bar?: number;
  /** a run that should have been the newest and did not start: what tells of its empty place */
  missing?: string;
}) {
  const bars = stripBars(runs, last);
  const navigate = useNavigate();
  const narrow = useLayout() !== 'wide';
  const [told, setTold] = useState<number>();
  // widened, it has no tip: that does not come back by itself
  if (told !== undefined && !narrow) setTold(undefined);
  const at = told === undefined ? -1 : bars.findIndex((b) => b.run.id === told);
  const { owner, repo: name } = repoParams(repo);
  // plain links: a strip has up to 30, a router Link each would cost the first paint
  const href = (n: number) => `${APP_BASE}r/${encodeURIComponent(owner)}/${encodeURIComponent(name)}/p/${n}`;
  const open = (n: number) =>
    void navigate({ to: '/r/$owner/$repo/p/$number', params: { owner, repo: name, number: String(n) } });
  // asked of the press: in Safari the click after a finger says it is a mouse's
  const pointer = useRef<string>(undefined);
  const tell = (e: MouseEvent<HTMLElement>) => {
    // the keyboard (no detail) and a mouse are on one bar
    if (!narrow || !e.detail || pointer.current === 'mouse') return;
    e.preventDefault();
    e.stopPropagation();
    const run = bars[nearest(e.currentTarget, e.clientX)]?.run;
    // without the code of the tip the run is opened, as in a wide window; not once the page was left for another
    const [strip, page] = [e.currentTarget, location.href];
    if (run)
      tip().then(
        () => setTold(run.id),
        () => strip.isConnected && location.href === page && open(run.number),
      );
  };
  const strip = (
    <span
      className="strip"
      style={{ height }}
      role="list"
      aria-label="Last runs, oldest first"
      onPointerDownCapture={(e) => {
        pointer.current = e.pointerType;
      }}
      onClickCapture={narrow ? tell : undefined}
    >
      {bars.map(({ run, kind, h }, i) => (
        <a
          key={run.id}
          role="listitem"
          href={href(run.number)}
          onClick={(e) => {
            if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
            e.preventDefault();
            open(run.number);
          }}
          className={'sb k-' + kind + (i === at ? ' told' : '')}
          style={{ height: Math.round(h * height), width: bar }}
          title={`#${run.number} · ${STATUS_WORD[kind] ?? run.status}${run.duration_s ? ' · ' + clock(run.duration_s) : ''}${run.title ? '\n' + run.title : ''}${run.cause_title ? '\n' + run.cause_title : ''}`}
          aria-label={`#${run.number} ${run.status}`}
        />
      ))}
      {missing && (
        <span className="sb k-missing" role="listitem" title={missing} aria-label={missing} style={{ height }} />
      )}
    </span>
  );
  return at < 0 ? (
    strip
  ) : (
    <>
      {strip}
      <Suspense fallback={null}>
        <RunTip
          bar={bars[at]!}
          before={bars[at - 1]?.run.id}
          after={bars[at + 1]?.run.id}
          onTell={setTold}
          onOpen={open}
        />
      </Suspense>
    </>
  );
});
