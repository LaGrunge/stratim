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

// How what is picked in the settings is saved: at once, one change at a time.
// Of those made while one is on its way the last is sent, so they are all of one
// setting; one can go back to what was there before the first of them. Without an answer
// the settings are read again, as the change may hold all the same.
import { HttpError } from './api/client';
import type { LevelSettings, SettingsPatch } from './api/types';
import { holds, madeAnew, ownIn } from './model/settings';

export interface Saving {
  /** asked for and not answered: what the page shows meanwhile */
  pending?: SettingsPatch;
  /** what holds now, in words */
  said?: string;
  /** to have it as it was before; none when nothing was changed */
  undo?: () => void;
  failed?: {
    error: unknown;
    /** the settings it was about */
    keys: string[];
    /** no: there was no answer, and the settings were not read since */
    known: boolean;
    /** of several, the ones before it were taken */
    last: boolean;
    /** none while it is found out what holds */
    again?: () => void;
  };
  /** of: the setting of a change that is asked about before it is sent */
  asks?: { of: string; yes: () => void; no: () => void };
}

export interface SaverOf {
  /** mine: changes before it that had no answer, and may hold */
  send: (patch: SettingsPatch, mine: readonly SettingsPatch[]) => Promise<unknown>;
  /** as they are now, from the server */
  read: () => Promise<LevelSettings>;
  /** as the page has them */
  now: () => LevelSettings | undefined;
  /** The setting it is asked about first; pending: what is on its way. */
  asks?: (patch: SettingsPatch, pending?: SettingsPatch) => string | undefined;
}

interface Change {
  patch: SettingsPatch;
  /** none of an undo: there is nothing to tell of it */
  said?: string;
}

/** Changes one after the other, before the first of them is told of. */
interface Series {
  /** what was before them */
  back?: SettingsPatch;
  /** one of them was taken */
  last?: boolean;
  /** there was no answer to one, and the settings were not read since */
  unsure?: boolean;
  /** those that were taken, or may have been */
  made?: readonly SettingsPatch[];
  /** those without an answer */
  mine?: readonly SettingsPatch[];
}

/** The server told that it did not take it; of its own trouble it cannot tell. */
const refused = (e: unknown) => e instanceof HttpError && e.status < 500;
/** Somebody else set the same meanwhile. */
const isTheirs = (e: unknown) => e instanceof HttpError && e.status === 409;

export class Saver {
  private state: Saving = {};
  private next?: Change;
  /** what the last change left as set: an undo is of that alone */
  private kept?: SettingsPatch;
  private question?: Saving['asks'];
  private busy = false;
  private readonly heard = new Set<() => void>();
  private readonly of: SaverOf;

  constructor(of: SaverOf) {
    this.of = of;
  }

  readonly get = () => this.state;
  readonly listen = (on: () => void) => {
    this.heard.add(on);
    return () => void this.heard.delete(on);
  };
  private set(state: Saving) {
    this.state = this.question ? { ...state, asks: this.question } : state;
    this.heard.forEach((on) => on());
  }

  /** Whether it holds in the end; no when it is left to a change that is on its way. */
  readonly save = (patch: SettingsPatch, said?: string): Promise<boolean> => this.ask({ patch, said });

  /** What was told of the last change is over. */
  readonly clear = () => {
    if (this.busy) return;
    this.question = undefined;
    this.set({});
  };

  /** The settings are read anew: what somebody else has changed since is not told as set, nor undone. */
  readonly check = () => {
    const { said, undo, failed } = this.state;
    if (this.busy || !(said || undo) || this.isKept()) return;
    this.set(failed ? { failed: { ...failed, last: false } } : {});
  };
  private isKept(): boolean {
    const is = this.of.now();
    return !is || !this.kept || holds(is, this.kept);
  }

  /** Sends it, or asks about it first. */
  private ask(change: Change, so?: Series): Promise<boolean> {
    const { asks: _, ...state } = this.state;
    this.question = undefined;
    const of = this.of.asks?.(change.patch, state.pending);
    if (!of) return this.start(change, so);
    const answer = (does?: () => void) => () => {
      this.question = undefined;
      const { asks: _, ...now } = this.state;
      this.set(now);
      does?.();
    };
    this.question = { of, yes: answer(() => void this.start(change, so)), no: answer() };
    this.set(state);
    return Promise.resolve(false);
  }

  /** Tries it again, of the settings as they are then; was: those it was made of. */
  private anew({ patch, said }: Change, was: LevelSettings | undefined, so?: Series) {
    return () => void this.ask({ patch: madeAnew(patch, was, this.of.now()), said }, so);
  }

  private take(): Change {
    const change = this.next!;
    this.next = undefined;
    return change;
  }
  private readonly waits = () => this.next !== undefined;

  /** so: what became of the ones before it, when it goes on with others. */
  private async start(change: Change, so: Series = {}): Promise<boolean> {
    this.next = change;
    this.set({ pending: change.patch });
    if (this.busy) return false;
    this.busy = true;
    let { back, last = false, unsure = false, made = [], mine = [] } = so;
    for (;;) {
      const change = this.take();
      const { patch, said } = change;
      const was = this.of.now();
      const before = was && ownIn(was, patch);
      const keys = Object.keys(patch);
      let error: unknown;
      let taken = true;
      try {
        await this.of.send(patch, mine);
        unsure = false;
        mine = [];
        made = [...made, patch];
      } catch (e) {
        error = e;
        taken = false;
        if (isTheirs(e)) {
          // theirs is shown: neither this one nor one that waits is sent without another word
          const { patch: latest, said } = this.next ?? change;
          this.next = undefined;
          this.busy = false;
          this.set({
            failed: { error, keys, known: true, last: false, again: this.anew({ patch: latest, said }, was) },
          });
          return false;
        }
        const lost = !refused(e);
        const earlier = made;
        if (lost) {
          mine = [...mine, patch];
          made = [...made, patch];
        }
        if (lost && said !== undefined) back ??= before;
        unsure ||= lost;
        if (!unsure) {
          // the right to change it is gone, or what is set is another by now
          void this.of.read().catch(() => {});
        } else if (!this.waits()) {
          this.set({ failed: { error, keys, known: false, last } });
          const is = await this.of.read().catch(() => undefined);
          if (is) {
            unsure = false;
            mine = [];
            taken = holds(is, patch);
            // one before it, whose answer was lost too, may be what holds
            last = !taken && !!back && !holds(is, back) && earlier.some((m) => holds(is, m));
            // none of them holds: what was before the next one is what was read
            if (!taken && !last) [back, made] = [undefined, []];
          }
        }
      }
      if (taken && said !== undefined) back ??= before;
      if (this.waits()) {
        last ||= taken;
        continue;
      }
      this.busy = false;
      const now = this.of.now();
      this.kept = now && ownIn(now, patch);
      const undo = back && (() => (this.isKept() ? void this.ask({ patch: back! }) : this.check()));
      if (taken) this.set(said === undefined ? {} : { said, undo });
      else {
        const again = this.anew(change, was, { back, last, unsure, made, mine });
        this.set({ undo: last ? undo : undefined, failed: { error, keys, known: !unsure, last, again } });
      }
      return taken;
    }
  }
}
