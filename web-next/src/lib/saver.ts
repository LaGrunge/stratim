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
import { holds, ownIn } from './model/settings';

export interface Saving {
  /** asked for and not answered: what the page shows meanwhile */
  pending?: SettingsPatch;
  /** what holds now, in words */
  said?: string;
  /** to have it as it was before; none when nothing was changed */
  undo?: () => void;
  failed?: {
    error: unknown;
    /** no: there was no answer, and the settings were not read since */
    known: boolean;
    /** of several, the ones before it were taken */
    last: boolean;
    /** none while it is found out what holds */
    again?: () => void;
  };
}

export interface SaverOf {
  send: (patch: SettingsPatch) => Promise<unknown>;
  /** as they are now, from the server */
  read: () => Promise<LevelSettings>;
  /** as the page has them */
  now: () => LevelSettings | undefined;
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
}

/** The server told that it did not take it; of its own trouble it cannot tell. */
const refused = (e: unknown) => e instanceof HttpError && e.status < 500;

export class Saver {
  private state: Saving = {};
  private next?: Change;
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
    this.state = state;
    this.heard.forEach((on) => on());
  }

  /** Whether it holds in the end; no when it is left to a change that is on its way. */
  readonly save = (patch: SettingsPatch, said?: string): Promise<boolean> => this.start({ patch, said });

  /** What was told of the last change is over. */
  readonly clear = () => {
    if (!this.busy) this.set({});
  };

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
    let { back, last = false, unsure = false } = so;
    for (;;) {
      const { patch, said } = this.take();
      const was = this.of.now();
      const before = was && ownIn(was, patch);
      let error: unknown;
      let taken = true;
      try {
        await this.of.send(patch);
        unsure = false;
      } catch (e) {
        error = e;
        taken = false;
        const lost = !refused(e);
        if (lost && said !== undefined) back ??= before;
        unsure ||= lost;
        if (!unsure) {
          // the right to change it is gone, or what is set is another by now
          void this.of.read().catch(() => {});
        } else if (!this.waits()) {
          this.set({ failed: { error, known: false, last } });
          const is = await this.of.read().catch(() => undefined);
          if (is) {
            unsure = false;
            taken = holds(is, patch);
            // one before it, whose answer was lost too, may be what holds
            last = !!back && !holds(is, back);
          }
        }
      }
      if (taken && said !== undefined) back ??= before;
      if (this.waits()) {
        last ||= taken;
        continue;
      }
      this.busy = false;
      const undo = back && (() => void this.start({ patch: back! }));
      if (taken) this.set(said === undefined ? {} : { said, undo });
      else {
        const again = () => void this.start({ patch, said }, { back, last, unsure });
        this.set({ undo: last ? undo : undefined, failed: { error, known: !unsure, last, again } });
      }
      return taken;
    }
  }
}
