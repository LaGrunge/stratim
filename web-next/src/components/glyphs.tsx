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

// Status glyphs and icons, drawn from the SVG sprite in index.html. Each
// status has its own shape (ring, disc, half disc, ring with a dot, struck
// ring, dash) so that it reads without color.
import { useState } from 'react';
import type { Kind } from '../lib/model/kind';

/** The period of the running glyph's beat: here only, the glyph sets its duration from it. */
export const BEAT_MS = 2400;

/**
 * How far into the beat a glyph drawn now starts: every running glyph of the
 * page beats together, on the document's clock, without a timer of its own.
 */
export const beatDelay = (now = performance.now()) => `-${Math.round(now % BEAT_MS)}ms`;

/**
 * What is in the symbol of a glyph, read from the sprite once: a list has
 * hundreds of glyphs, and for each use of a symbol the browser makes a tree of
 * elements of its own. There is no sprite in a test without a page.
 */
const insides: Record<string, { __html: string }> = {};
const insideOf = (kind: string) =>
  (insides[kind] ??= { __html: globalThis.document?.getElementById('g-' + kind)?.innerHTML ?? '' });

export function Glyph({ kind, size = 12, label }: { kind: Kind | 'cause' | 'credit'; size?: number; label?: string }) {
  const a11y = { 'aria-hidden': label ? undefined : true, 'aria-label': label, role: label ? 'img' : undefined };
  if (kind === 'run') return <RunGlyph size={size} a11y={a11y} />;
  return (
    <svg
      className={'g g-' + kind}
      width={size}
      height={size}
      viewBox="0 0 12 12"
      {...a11y}
      dangerouslySetInnerHTML={insideOf(kind)}
    />
  );
}

/**
 * The running glyph, drawn in place, not from the sprite, so that its dot can
 * beat; a ring with a dot, still, when motion is reduced. Its place in the
 * beat is taken once, when it is first drawn: a render does not move it.
 */
function RunGlyph({ size, a11y }: { size: number; a11y: Record<string, unknown> }) {
  const [delay] = useState(() => beatDelay());
  return (
    <svg className="g g-run" width={size} height={size} viewBox="0 0 12 12" {...a11y}>
      <circle cx="6" cy="6" r="4.25" fill="none" stroke="currentColor" strokeWidth="1.5" />
      <circle
        className="beat"
        cx="6"
        cy="6"
        r="1.6"
        fill="currentColor"
        style={{ animationDuration: `${BEAT_MS}ms`, animationDelay: delay }}
      />
    </svg>
  );
}

export type IconName =
  | 'search'
  | 'chev-r'
  | 'chev-d'
  | 'restart'
  | 'ext'
  | 'more'
  | 'compare'
  | 'brief'
  | 'x'
  | 'expand'
  | 'wrap'
  | 'clock'
  | 'actions'
  | 'gear'
  | 'pr'
  | 'main'
  | 'pipes'
  | 'grid'
  | 'flakes'
  | 'stats'
  | 'team'
  | 'repo'
  | 'collapse'
  | 'push'
  | 'manual'
  | 'cron'
  | 'filter'
  | 'check'
  | 'how'
  | 'cal'
  | 'theme'
  | 'copy'
  | 'file'
  | 'down'
  | 'link';

export function Icon({ name, size = 16 }: { name: IconName; size?: number }) {
  return (
    <svg className="ic" width={size} height={size} aria-hidden="true">
      <use href={'#i-' + name} />
    </svg>
  );
}
