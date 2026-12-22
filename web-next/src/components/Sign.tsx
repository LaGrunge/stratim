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
import { Icon, type IconName } from './glyphs';

/** The sign of a screen: its icon of the rail in a tile; small, in the crumbs of a page inside it. */
export function Sign({ icon, small }: { icon: IconName; small?: boolean }) {
  return (
    <span className={'sign' + (small ? ' sm' : '')} aria-hidden="true">
      <Icon name={icon} size={small ? 16 : 20} />
    </span>
  );
}

/** The title of a screen, in its .phd: the sign, then the name. */
export function ScreenTitle({ icon, children }: { icon: IconName; children: ReactNode }) {
  return (
    <h1>
      <Sign icon={icon} />
      {children}
    </h1>
  );
}
