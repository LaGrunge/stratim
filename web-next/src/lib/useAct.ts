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

// One action at a time on what a page shows: a second press does nothing, and
// one that fails after the page was left is told over the page that is open then.
import { useEffect, useRef, useState } from 'react';
import { useRouter } from '@tanstack/react-router';
import type { Went } from './api/changeRepo';
import { tellLost } from './left';

export interface Failed {
  /** the action, as run() was told it */
  of: string;
  known: boolean;
  why: string;
  status?: number;
  /** what of it was done, and what not */
  what?: string;
}

export function useAct() {
  const router = useRouter();
  const [busy, setBusy] = useState<string>();
  const [failed, setFailed] = useState<Failed>();
  const sending = useRef(false);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => void (alive.current = false);
  }, []);

  /**
   * repo: whose settings are opened if it failed unseen; lost: what did not happen then, as in “was not
   * turned off”. The answer is of one that was done, and whether the page is still read.
   */
  async function run(
    of: string,
    { repo, lost }: { repo: string; lost: string },
    ask: () => Promise<Went>,
  ): Promise<{ went: Went & { is: 'done' }; here: boolean } | undefined> {
    if (sending.current) return undefined;
    sending.current = true;
    setBusy(of);
    setFailed(undefined);
    // of the router: another page may be on its way while this one is still shown
    const from = router.latestLocation.pathname;
    const went = await ask();
    sending.current = false;
    const here = alive.current && router.latestLocation.pathname === from;
    if (alive.current) setBusy(undefined);
    const tell = (what: string, known: boolean, why: string) =>
      tellLost({ at: 'repo', name: repo, section: 'repository', title: repo, what, known, why });
    if (went.is === 'done') {
      if (went.but && !here) tell(`${repo} was ${lost}.`, true, went.but);
      return { went, here };
    }
    const { known, why, status, what: part } = went;
    if (here) setFailed({ of, known, why, status, what: part });
    else {
      const what = part
        ? `${repo}: ${part}`
        : known
          ? `${repo} was not ${lost}.`
          : `It is not known whether ${repo} was ${lost}.`;
      tell(what, known, why);
    }
    return undefined;
  }
  return { busy, failed, run, clear: () => setFailed(undefined) };
}
