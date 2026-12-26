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

// The logo of the rail, and of the menu of a phone. Pressed, the bird flaps
// its wings three times and settles. The bird that moves (flap.svg) is read
// when the logo is pointed at or pressed, never with the page. It is as good
// as the logo to the pixel where it starts and ends, so that they change places unseen.
import { useState } from 'react';
import { APP_BASE } from '../../lib/base';

const read = () => import('./flap.svg?raw').then((m) => m.default);
const still = () => matchMedia('(prefers-reduced-motion: reduce)').matches;
/** Not come, nothing moves. */
const none = () => {};

export function Logo() {
  /** the bird, while it flies: pressed meanwhile, it flies on */
  const [bird, setBird] = useState<string>();
  return (
    <button
      type="button"
      className="logo"
      aria-label="Flap the wings of the Stratim bird"
      onPointerEnter={() => still() || void read().catch(none)}
      onClick={() => still() || void read().then(setBird, none)}
    >
      <img
        src={APP_BASE + 'logo.svg'}
        width={48}
        height={48}
        alt=""
        style={{ visibility: bird ? 'hidden' : undefined }}
        data-testid="logo"
      />
      {bird && (
        <span
          aria-hidden="true"
          data-testid="flap"
          onAnimationEnd={() => setBird(undefined)}
          dangerouslySetInnerHTML={{ __html: bird }}
        />
      )}
    </button>
  );
}
