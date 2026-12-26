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

// The repositories the server reaches the forge for with the access of a user, handed
// over to another: one after the other, as the forge is asked about each.
import { useEffect, useId, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { handedOver, handOver, type Ended } from '../../lib/api/people';
import { userContentsQ } from '../../lib/api/peopleList';
import type { UserContents, UserRow } from '../../lib/api/types';
import { count } from '../../lib/format';
import { reasonOf } from '../../lib/reason';
import { useSecondClick } from '../../lib/secondClick';
import { Why } from '../SignedOut';
import type { useRows } from './useRows';

type Repo = UserContents['repos'][number];
export interface HandOverProps {
  title: string;
  /** what the message is about, if the page is left */
  name: string;
  /** the user who holds them, whose repositories are read; or those that are given */
  of: UserRow | Repo[];
  /** who may take them */
  heirs: readonly UserRow[];
  the: Pick<ReturnType<typeof useRows<string>>, 'busy' | 'does' | 'close' | 'alive' | 'setSaid'>;
}

const many = (n: number) => count(n, 'repository', 'repositories');

export default function HandOver(props: HandOverProps) {
  const { of, the, title } = props;
  const given = Array.isArray(of) ? of : undefined;
  const box = useRef<HTMLDivElement>(null);
  const read = useQuery({ ...userContentsQ(Array.isArray(of) ? 0 : of.id), enabled: !given });
  // the list as it was read first: what is handed over stays in it, with a word
  const [first, setFirst] = useState(given);
  if (read.data && !first) setFirst(read.data.repos);
  useSecondClick();
  useEffect(() => {
    // a menu that closes gives the focus back after this
    const t = setTimeout(() => box.current?.focus({ preventScroll: true }));
    box.current?.scrollIntoView({ block: 'nearest' });
    return () => clearTimeout(t);
  }, []);
  return (
    <div
      className="p-h"
      ref={box}
      role="group"
      aria-label={title}
      tabIndex={-1}
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.preventDefault();
        the.close();
      }}
    >
      <h3>{title}</h3>
      {first ? (
        <Repos {...props} repos={first} />
      ) : (
        <>
          <p role={read.error ? 'alert' : undefined}>
            {read.error && !read.isFetching ? `It could not be read. ${reasonOf(read.error)}` : 'Reading what it is…'}
          </p>
          <div className="bt">
            <button type="button" className="btn quiet" onClick={the.close}>
              Close
            </button>
            {read.error && (
              <button type="button" className="btn" onClick={() => void read.refetch()}>
                Try again
              </button>
            )}
          </div>
        </>
      )}
    </div>
  );
}

function Repos({
  name,
  heirs,
  the: { busy, does, close, alive, setSaid },
  repos,
}: HandOverProps & { repos: readonly Repo[] }) {
  const qc = useQueryClient();
  const id = useId();
  const [to, setTo] = useState('');
  const [went, setWent] = useState<Record<number, Ended>>({});
  const [now, setNow] = useState<number>();
  const [fault, setFault] = useState(false);
  const select = useRef<HTMLSelectElement>(null);
  const heir = heirs.find((u) => String(u.id) === to);
  const left = repos.filter((r) => went[r.id]?.is !== 'done');
  const failed = left.filter((r) => went[r.id]).length;

  const start = () => {
    if (busy) return;
    if (!heir) {
      setFault(true);
      select.current?.focus();
      return;
    }
    void does(`Hand over of ${name}`, async () => {
      let done = 0;
      let bad = 0;
      for (const [n, r] of left.entries()) {
        // nobody is there to see how it goes: the rest stays
        if (!alive.current) {
          void handedOver(qc);
          return {
            is: 'failed',
            known: true,
            why: `The page was left: ${done} of ${many(left.length)} handed over to ${heir.login}, ${left.length - n} not tried.`,
          };
        }
        setNow(r.id);
        const how = await handOver(qc, r.id, heir.id);
        if (how.is === 'done') done++;
        else bad++;
        setWent((was) => ({ ...was, [r.id]: how }));
      }
      setNow(undefined);
      await handedOver(qc);
      if (alive.current) {
        if (!bad) setSaid(`${many(done)} handed over to ${heir.login}.`);
      } else if (bad)
        return { is: 'failed', known: true, why: `${done} of ${many(left.length)} handed over to ${heir.login}.` };
      return { is: 'done' };
    });
  };

  if (!repos.length)
    return (
      <>
        <p>Nothing is left to hand over.</p>
        <div className="bt">
          <button type="button" className="btn" onClick={close}>
            Close
          </button>
        </div>
      </>
    );
  return (
    <>
      <p>
        With the access of a user to the forge the server reads the configs, sets the states of the commits and looks
        after the webhooks. Who takes over has signed in here, and administers the repository on the forge.
      </p>
      <ul aria-label="Repositories">
        {repos.map((r) => {
          const how = went[r.id];
          return (
            <li key={r.id}>
              <code>{r.full_name}</code>
              {now === r.id ? (
                <span>Asking the forge…</span>
              ) : how?.is === 'done' ? (
                <span className="ok">Handed over</span>
              ) : how ? (
                <span className="no">
                  {how.known ? 'Not handed over.' : 'Not known whether it is handed over.'} <Why text={how.why} />
                </span>
              ) : r.state === 'no_access' ? (
                <span className="no">The forge refuses their access</span>
              ) : (
                r.lost && <span>of their own organization: deleted with them all the same</span>
              )}
            </li>
          );
        })}
      </ul>
      <p role="status" className="vh">
        {busy ? 'The forge is asked about each.' : ''}
      </p>
      {!!left.length &&
        (heirs.length ? (
          <div className="to">
            <label htmlFor={id}>To</label>
            <select
              id={id}
              ref={select}
              className={fault ? 'in bad' : 'in'}
              aria-invalid={fault}
              aria-describedby={id + 'h'}
              disabled={busy}
              value={heir ? to : ''}
              onChange={(e) => {
                setTo(e.target.value);
                setFault(false);
              }}
            >
              <option value="" disabled>
                Pick a user
              </option>
              {heirs.map((u) => (
                <option key={u.id} value={u.id}>
                  {u.login}
                  {u.refused ? ' (the forge refuses theirs too)' : ''}
                </option>
              ))}
            </select>
            <span id={id + 'h'} className={fault ? 'er' : 'vh'}>
              {fault ? 'Whom to?' : 'Who has signed in here from the same forge'}
            </span>
          </div>
        ) : (
          <p className="er">Nobody else has signed in here from the same forge. Ask somebody to, then hand over.</p>
        ))}
      {failed > 0 && !busy && (
        <p className="er" role="alert">
          <b>{many(failed)} not handed over.</b> See why beside each; pick somebody else, or try again.
        </p>
      )}
      <div className="bt">
        <button type="button" className="btn quiet" aria-disabled={busy} onClick={close}>
          Close
        </button>
        {!!left.length && !!heirs.length && (
          <button type="button" className="btn pri" aria-disabled={busy} onClick={start}>
            {busy ? 'Handing over…' : `Hand over ${many(left.length)}`}
          </button>
        )}
      </div>
    </>
  );
}
