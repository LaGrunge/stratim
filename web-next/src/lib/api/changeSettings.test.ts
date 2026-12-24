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

import { QueryClient } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { changeSettings, readSettings } from './changeSettings';
import { keys } from './client';
import { settingsQ } from './settings';
import type { LevelSettings } from './types';

/** The settings the server has, of two keys, and who set the first last. */
const settings = (version: string, minutes?: number, file?: string): LevelSettings => ({
  id: 2,
  name: 'acme/engine',
  can_change: true,
  rights_state: 'fresh',
  version,
  settings: {
    timeout_minutes: { value: minutes ?? 60, own: minutes, can_change: true, changed: { by: 'bob', at: '' } },
    config_file: { value: file ?? '', own: file, can_change: true },
  },
});

let answers: { status: number; body: unknown }[];
let sent: { settings: unknown; version?: string }[];
let qc: QueryClient;
const { queryKey } = settingsQ.of('repo', 2);
const change = (to: number | null) => changeSettings(qc, 'repo', 2, { timeout_minutes: to });
const conflict = (now: LevelSettings) => ({
  status: 409,
  body: { error: { code: 'conflict', message: 'the settings were changed meanwhile', settings: now } },
});

beforeEach(() => {
  sent = [];
  qc = new QueryClient();
  qc.setQueryData(keys.whoami, { user: { id: 1, login: 'ann' }, csrf: 'token' });
  qc.setQueryData(queryKey, settings('1'));
  vi.stubGlobal('fetch', (_: string, init: RequestInit) => {
    sent.push(JSON.parse(init.body as string) as (typeof sent)[0]);
    const { status, body } = answers.shift()!;
    return Promise.resolve(new Response(JSON.stringify(body), { status }));
  });
});
afterEach(() => vi.unstubAllGlobals());

it('sends the version that was read, and keeps what is told', async () => {
  answers = [{ status: 200, body: settings('2', 90) }];
  await change(90);
  expect(sent).toEqual([{ settings: { timeout_minutes: 90 }, version: '1' }]);
  expect(qc.getQueryData(queryKey)?.settings.timeout_minutes?.own).toBe(90);
});

it('is sent once more when somebody changed another setting', async () => {
  answers = [conflict(settings('5', undefined, '.ci/')), { status: 200, body: settings('6', 90, '.ci/') }];
  await change(90);
  expect(sent.map((s) => s.version)).toEqual(['1', '5']);
  expect(qc.getQueryData(queryKey)?.version).toBe('6');
});

it('is refused when somebody changed the same, and theirs is shown', async () => {
  answers = [conflict(settings('5', 30))];
  await expect(change(90)).rejects.toThrow('It was set to 30 by bob meanwhile');
  expect(sent).toHaveLength(1);
  expect(qc.getQueryData(queryKey)?.settings.timeout_minutes?.own).toBe(30);
});

it('is done when somebody set just that', async () => {
  answers = [conflict(settings('5', 90))];
  await change(90);
  expect(sent).toHaveLength(1);
  expect(qc.getQueryData(queryKey)?.version).toBe('5');
});

it('ends when others go on changing', async () => {
  answers = ['5', '6', '7', '8', '9'].map((v) => conflict(settings(v)));
  await expect(change(90)).rejects.toThrow('Others are changing these settings just now');
  expect(sent).toHaveLength(4);
});

it('names the one of several that somebody changed', async () => {
  answers = [conflict(settings('5', 30))];
  const patch = { config_file: '.ci/', timeout_minutes: 90 };
  await expect(changeSettings(qc, 'repo', 2, patch)).rejects.toThrow('timeout_minutes was set to 30 by bob meanwhile');
});

it('changes of one repository go one after the other, each with the version of the one before', async () => {
  answers = [
    { status: 200, body: settings('2', 90) },
    { status: 200, body: settings('3', 90, '.ci/') },
  ];
  const both = [change(90), changeSettings(qc, 'repo', 2, { config_file: '.ci/' })];
  await new Promise((ok) => setTimeout(ok));
  await Promise.all(both);
  expect(sent.map((s) => s.version)).toEqual(['1', '2']);
  expect(qc.getQueryData(queryKey)?.version).toBe('3');
});

it('one that waited is refused when the answer before it brings another value of the same', async () => {
  answers = [{ status: 200, body: settings('5', 30, '.ci/') }];
  const file = changeSettings(qc, 'repo', 2, { config_file: '.ci/' });
  const minutes = change(90);
  await file;
  await expect(minutes).rejects.toThrow('It was set to 30 by bob meanwhile');
  expect(sent).toHaveLength(1);
});

it('one that fails does not hold up the next', async () => {
  answers = [
    { status: 503, body: { error: { code: 'unavailable', message: 'down' } } },
    { status: 200, body: settings('2', undefined, '.ci/') },
  ];
  const first = change(90);
  const next = changeSettings(qc, 'repo', 2, { config_file: '.ci/' });
  await expect(first).rejects.toThrow('down');
  await next;
  expect(sent).toHaveLength(2);
});

it('one of the page itself, whose answer was lost, is not of somebody else', async () => {
  answers = [conflict(settings('2', 90)), { status: 200, body: settings('3', 120) }];
  await changeSettings(qc, 'repo', 2, { timeout_minutes: 120 }, [{ timeout_minutes: 90 }]);
  expect(sent.map((s) => s.version)).toEqual(['1', '2']);
});

describe('a request with no answer', () => {
  beforeEach(() => void vi.useFakeTimers());
  afterEach(() => void vi.useRealTimers());

  it('ends after half a minute, and the next one goes', async () => {
    const calls: { method?: string; signal?: AbortSignal | null }[] = [];
    vi.stubGlobal('fetch', (_: string, init: RequestInit) => {
      calls.push(init);
      return calls.length < 3
        ? new Promise(() => {})
        : Promise.resolve(new Response(JSON.stringify(settings('2', 90)), { status: 200 }));
    });
    const lost = Promise.allSettled([change(90), readSettings(qc, 'repo', 2)]);
    const next = change(90);
    await vi.advanceTimersByTimeAsync(29_000);
    expect(calls).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1_500);
    expect(calls).toHaveLength(2);
    expect(calls[0]!.signal!.aborted).toBe(true);
    await vi.advanceTimersByTimeAsync(30_000);
    for (const one of await lost)
      expect(one).toMatchObject({ status: 'rejected', reason: { message: 'The server did not answer in time.' } });
    await next;
    expect(calls).toHaveLength(3);
    expect(qc.getQueryData(queryKey)?.version).toBe('2');
  });
});
