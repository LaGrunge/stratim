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

// What the lists of the settings tell of a change: how it went, and that it is not saved.
import type { Went } from '../../lib/api/changeHeld';
import { Bar } from './Ask';
import type { useCard } from './useCard';

/** What was asked of one did not go; what: that it was not. */
export const NotDone = ({ went, what }: { went: { known: boolean; why: string }; what: string }) => (
  <>
    <b>{went.known ? `It was not ${what}.` : `It is not known whether it was ${what}.`}</b> {went.why}
  </>
);

/** How the last try went. */
export function How<T>({ went, now, fresh }: { went: Went<T>; now: (key: string, of: T) => string; fresh: boolean }) {
  switch (went.is) {
    case 'met':
      return (
        <>
          <b>Somebody else changed it too:</b> {went.keys.map((key) => now(key, went.now)).join('; ')}. Save again to
          have yours.
        </>
      );
    case 'taken':
      return <b>Not saved: somebody else made one of this name meanwhile.</b>;
    case 'unsure':
      return (
        <>
          <b>It is not known whether it was saved.</b> No answer came. One of this name is there now with the same
          fields, and it may be of somebody else. Save again: then it has what you typed.
        </>
      );
    case 'gone':
      return <b>Not saved: somebody else deleted it meanwhile.</b>;
    case 'failed':
      return went.known ? (
        <>
          <b>It was not saved.</b> {went.why}
        </>
      ) : (
        <>
          <b>It is not known whether it was saved.</b> {went.why}{' '}
          {fresh ? 'See the list before you save it again.' : 'Save again: it changes nothing twice.'}
        </>
      );
    default:
      return null;
  }
}

/** The end of a card: what was said last, and what is asked of a form that is not saved. */
export function CardEnd({
  the: { said, leaving, stay, aside, busy, setAside, close },
  called,
  one,
}: {
  the: Pick<ReturnType<typeof useCard>, 'said' | 'leaving' | 'stay' | 'aside' | 'busy' | 'setAside' | 'close'>;
  called: string;
  /** a secret */
  one: string;
}) {
  return (
    <>
      <p role="status" className={said ? 'foot h-s' : 'vh'}>
        {said}
      </p>
      {leaving.status === 'blocked' ? (
        <Bar title="Leave without saving?" no="Stay" yes="Leave" esc onNo={stay} onYes={leaving.proceed}>
          What you typed of {called || `a new ${one}`} is lost.
        </Bar>
      ) : (
        aside && (
          <Bar
            title={`${called || `A new ${one}`} is not saved.`}
            no="Go on"
            yes="Throw it away"
            busy={busy}
            onNo={() => setAside(false)}
            onYes={close}
          >
            What you typed is kept while this page is open.
          </Bar>
        )
      )}
    </>
  );
}
