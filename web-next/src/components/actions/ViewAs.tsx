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

// Whose queue Actions shows: the user's own, or that of another, to look at.
import { useEffect, useRef } from 'react';
import { Link } from '@tanstack/react-router';
import { menuKeys, useFocusBack } from '../../lib/focus';
import { usePopover } from '../../lib/hooks';
import { useLayout } from '../../lib/layout';
import { Icon } from '../glyphs';
import { lazyPart } from '../lazyPart';
import { Face } from '../Names';

const menu = () => import('./PeopleMenu');
const PeopleMenu = lazyPart(
  'The people could not be shown.',
  async () => ({ default: (await menu()).PeopleMenu }),
  undefined,
  true,
);

/** as: the login of another whose queue it is. */
export function ViewAs({ me, as }: { me: string; as: string | undefined }) {
  const { open, setOpen, ref } = usePopover<HTMLDivElement>();
  const button = useFocusBack(open);
  const phone = useLayout() === 'phone';
  const shown = as ?? me;
  const says = as ? `View as: ${as}` : 'View as another person';
  const was = useRef(as);
  // what led to the other queue is gone with the one before
  useEffect(() => {
    if (was.current === as) return;
    was.current = as;
    if (document.activeElement === document.body) button.current?.focus({ preventScroll: true });
  }, [as, button]);
  return (
    <div className="pop-anchor newrun" ref={ref} onKeyDown={menuKeys}>
      <button
        type="button"
        ref={button}
        className={'btn vas' + (as ? ' set' : '')}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={says}
        title={says}
        onClick={() => setOpen(!open)}
        data-testid="view-as"
      >
        {as ? <Face login={as} size={22} /> : <Looked />}
        {!phone && <span className="l">View as {as && <b>{as}</b>}</span>}
        <Icon name="chev-d" size={14} />
      </button>
      {open && <PeopleMenu me={me} shown={shown} onClose={() => setOpen(false)} />}
    </div>
  );
}

/** Somebody in a frame, as looked at. */
const Looked = () => (
  <svg className="pi" viewBox="0 0 22 22" width={22} height={22} aria-hidden="true">
    <circle cx="11" cy="8.5" r="2.5" />
    <path d="M6.5 16c0-2.6 2-4.3 4.5-4.3s4.5 1.7 4.5 4.3M2.5 6V2.5H6M16 2.5h3.5V6M19.5 16v3.5H16M6 19.5H2.5V16" />
  </svg>
);

/** That it is not the user's own, and the way back. */
export function Theirs({ login, where }: { login: string; where: string }) {
  return (
    <div className="theirs" data-testid="theirs">
      <Face login={login} size={28} />
      <span>
        <b>This is the queue of {login}</b> {where}. Runs to approve are not shown.
      </span>
      <Link to="/" className="btn sm">
        Back to yours
      </Link>
    </div>
  );
}
