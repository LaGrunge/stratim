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

// What is typed in a section and waits for its button: one bar tells of all of
// it, and asks before it is lost.
import { useCallback, useEffect, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useBlocker } from '@tanstack/react-router';
import { HttpError } from '../../lib/api/client';
import { tryChange } from '../../lib/api/changeSettings';
import type { SetsAt } from '../../lib/api/settings';
import type * as G from '../../lib/api/generated';
import type { LevelSettings } from '../../lib/api/types';
import { useWhoami } from '../../lib/hooks';
import type { OrgSearch } from '../../lib/settingsLinks';
import { useLayout } from '../../lib/layout';
import { faultOf, followers, holdsWord, textOf, typedValue, type Spec } from '../../lib/model/fields';
import { reasonOf } from '../../lib/reason';
import { useSecondClick } from '../../lib/secondClick';
import { Foot, told, useSaving, whyOf } from './saving';

/** So long after the last key the server is asked what it says to it. */
const TRY_MS = 400;

/** Where the setting is typed. */
export const inputOf = (key: string) => `[id="${CSS.escape(key)}"] input`;

/** Who leaves during a Save waits so long for its answer, before it is asked. */
const ANSWER_MS = 5000;

interface Fault {
  key?: string;
  fault: string;
}

/** The texts that are not saved yet, by the key of their setting. */
export function useDrafts(at: SetsAt, s: LevelSettings, of: G.SettingsSection | undefined, fields: readonly Spec[]) {
  const qc = useQueryClient();
  const user = useWhoami(true)?.user;
  const saves = useSaving(at, s.id, ['.op .in input'], { section: of?.key ?? '', title: of?.title ?? 'A setting' });
  const { pending, failed } = saves.saving;
  const [texts, setTexts] = useState<Record<string, string>>({});
  /** entries of lists that are typed and not added */
  const entries = useRef(new Map<string, string>());
  /** from Save until the page has what became of it */
  const [going, setGoing] = useState(false);
  /** what the server says to them, and to which */
  const [tried, setTried] = useState<Fault & { of: string }>();
  // one as what holds is no change, and one that may not be changed any more is none
  const specs = fields.filter(({ key }) => {
    const is = s.settings[key];
    return is?.can_change && texts[key] !== undefined && texts[key].trim() !== textOf(is.value);
  });
  const keys = specs.map((f) => f.key);
  const read = specs.map((f) => ({
    key: f.key,
    ...typedValue(f, texts[f.key]!, user && !user.admin ? f.max : undefined),
  }));
  const bad = read.find((r) => r.fault);
  const patch = Object.fromEntries(read.map(({ key, to }) => [key, to]));
  const asked = keys.length && !bad ? JSON.stringify(patch) : '';
  const fault: Fault | undefined = bad ? { key: bad.key, fault: bad.fault! } : tried?.of === asked ? tried : undefined;
  // also while it is found out what became of a change
  const busy = going || !!pending || (!!failed && !failed.again);

  useEffect(() => {
    if (!asked) return;
    const end = new AbortController();
    const timer = setTimeout(() => {
      const of = JSON.parse(asked) as Record<string, unknown>;
      tryChange(qc, at, s.id, of, end.signal).then(
        () => setTried(undefined),
        (e: unknown) => {
          // of the server's own trouble Save will tell
          if (e instanceof HttpError && [400, 403].includes(e.status))
            setTried({ of: asked, ...faultOf(e.message, Object.keys(of)) });
        },
      );
    }, TRY_MS);
    return () => {
      clearTimeout(timer);
      end.abort();
    };
  }, [asked, at, s.id, qc]);

  const drop = (goes: (key: string, text: string) => boolean) =>
    setTexts((was) => Object.fromEntries(Object.entries(was).filter(([key, text]) => !goes(key, text))));
  const focus = (key: string) => document.getElementById(key)?.querySelector('input')?.focus();
  return {
    saves,
    specs,
    entries: entries.current,
    keys,
    fault,
    busy,
    text: (key: string) => texts[key] ?? textOf(s.settings[key]?.value),
    type: (key: string, text: string) => {
      saves.clear();
      setTexts((was) => ({ ...was, [key]: text }));
    },
    cancel: saves.press(() => {
      saves.clear();
      setTexts({});
    }),
    save: async () => {
      if (busy || !keys.length) return;
      if (fault) return focus(fault.key ?? keys[0]!);
      const sent = texts;
      setGoing(true);
      // the button goes meanwhile
      const taken = await new Promise<boolean>((ok) =>
        saves.press(() => void saves.save(patch, holdsWord(at, specs)).then(ok), inputOf(keys[0]!))(),
      );
      const { error } = saves.now().failed ?? {};
      if (taken) {
        // what was typed since stays
        drop((key, text) => text === sent[key]);
      } else if (error instanceof HttpError && [400, 403].includes(error.status)) {
        // told at its field, as it is before it is sent
        const said = faultOf(error.message, keys);
        if (said.key) {
          setTried({ of: JSON.stringify(patch), ...said });
          saves.clear();
          focus(said.key);
        }
      }
      setGoing(false);
    },
    reset: (spec: Spec) => {
      if (busy) return;
      drop((key) => key === spec.key);
      void saves.save({ [spec.key]: null }, holdsWord(at, [spec]));
    },
  };
}

/** An organization of the same name on another forge is another. */
const forgeOf = ({ search }: { search: object }) => (search as OrgSearch).forge;

export type Drafts = ReturnType<typeof useDrafts>;

export function Bar({ drafts, overrides }: { drafts: Drafts; overrides?: Record<string, G.SettingOverrides> }) {
  const { saves, specs, busy, fault } = drafts;
  const { pending, said, failed } = saves.saving;
  const phone = useLayout() === 'phone';
  const unsaved = specs.length > 0;
  const is = useRef({ unsaved, busy });
  const waits = useRef<(() => void)[]>([]);
  useEffect(() => {
    is.current = { unsaved, busy };
    if (!busy) waits.current.splice(0).forEach((go) => go());
  });
  const { entries } = drafts;
  const holds = useCallback(() => is.current.unsaved || entries.size > 0, [entries]);
  const asks = useCallback(
    async ({ current, next }: Record<'current' | 'next', { pathname: string; search: object }>) => {
      // to another setting of the same page: nothing is lost
      if (current.pathname === next.pathname && forgeOf(current) === forgeOf(next)) return false;
      // it is on its way: who leaves asks only when it was not taken
      if (is.current.unsaved && is.current.busy)
        await new Promise<void>((go) => {
          waits.current.push(go);
          setTimeout(go, ANSWER_MS);
        });
      return holds();
    },
    [holds],
  );
  const leaving = useBlocker({ shouldBlockFn: asks, enableBeforeUnload: holds, withResolver: true });
  const blocked = leaving.status === 'blocked';
  useSecondClick(blocked);
  useSecondClick(unsaved);
  // saved after all, while it was asked
  useEffect(() => {
    if (blocked && !busy && !holds()) leaving.proceed();
  });
  const stay = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (blocked) stay.current?.focus();
  }, [blocked]);

  if (blocked)
    return (
      <div
        className="foot sv chg"
        role="group"
        aria-label="Leave without saving?"
        onKeyDown={(e) => {
          if (e.key !== 'Escape') return;
          e.preventDefault();
          leaving.reset();
        }}
      >
        <span>
          <b>Leave without saving?</b> What you typed here is lost.
        </span>
        <button
          type="button"
          className="btn quiet"
          onClick={() => {
            // how the save went is known, and not told on the next page
            saves.clear();
            leaving.proceed();
          }}
        >
          Leave
        </button>
        <button type="button" className="btn" ref={stay} onClick={leaving.reset}>
          Stay
        </button>
      </div>
    );
  if (!unsaved || pending)
    return (
      (pending || said || failed) && (
        <div className="sv">
          <Foot of={saves} can>
            {null}
          </Foot>
        </div>
      )
    );
  const n = specs.length === 1 ? '1 change' : `${specs.length} changes`;
  const where = specs.length === 1 ? followers(overrides?.[specs[0]!.key]) : '';
  return (
    <div className={'foot sv ' + (failed ? 'bad' : 'chg')} role={failed ? 'alert' : 'status'}>
      <span>
        {failed ? (
          <>
            <b>{told(failed)}</b> {whyOf(failed)}
          </>
        ) : fault && !fault.key ? (
          reasonOf(fault.fault)
        ) : fault ? (
          <>
            <b>Not saved:</b> {specs.find((f) => f.key === fault.key)?.title} needs a fix.
          </>
        ) : phone ? (
          n
        ) : (
          <>
            <b>Not saved yet.</b> {specs.length === 1 ? specs[0]!.title : n}. {holdsWord('repo', specs)} {where}
          </>
        )}
      </span>
      <button type="button" className="btn quiet" onClick={drafts.cancel}>
        Cancel
      </button>
      <button type="button" className="btn pri" aria-disabled={busy} onClick={() => void drafts.save()}>
        Save
      </button>
    </div>
  );
}
