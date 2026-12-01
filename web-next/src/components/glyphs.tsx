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
import type { Kind } from '../lib/model/pipeline';

export function Glyph({ kind, size = 12, label }: { kind: Kind | 'cause'; size?: number; label?: string }) {
  return (
    <svg
      className={'g g-' + kind}
      width={size}
      height={size}
      aria-hidden={label ? undefined : true}
      aria-label={label}
      role={label ? 'img' : undefined}
    >
      <use href={'#g-' + kind} />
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
  | 'pr'
  | 'main'
  | 'pipes'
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
  | 'theme'
  | 'copy'
  | 'link';

export function Icon({ name, size = 16 }: { name: IconName; size?: number }) {
  return (
    <svg className="ic" width={size} height={size} aria-hidden="true">
      <use href={'#i-' + name} />
    </svg>
  );
}
