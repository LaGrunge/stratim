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
import { describe, expect, it } from 'vitest';
import { HttpError } from '../api/client';
import type { Canceled, PipelineSummary, Whoami } from '../api/types';
import {
  canceledParts,
  firstError,
  firstNote,
  logCurl,
  logUrl,
  metadataCommand,
  metadataError,
  metadataFile,
  pipelineMenu,
} from './menu';

describe('canceledParts', () => {
  it.each<[Canceled | undefined, ReturnType<typeof canceledParts>]>([
    [{ by: 'user', user: 'LaGrunge' }, ['Canceled by LaGrunge']],
    [{ by: 'user', user: 'LaGrunge', token: 'deploy-bot' }, ['Canceled by deploy-bot, a token of LaGrunge']],
    [{ by: 'step', step: 'lint' }, ['Canceled by step lint (', { code: 'failure: cancel' }, ')']],
    [{ by: 'newer', pipeline: 4520 }, ['Canceled: ', { run: 4520 }, ' is newer']],
    [{ by: 'of later' }, undefined],
    [undefined, undefined],
  ])('%j', (c, want) => expect(canceledParts(c)).toEqual(want));
});

describe('pipelineMenu', () => {
  const p = (status: string, workflows: string[], push = false) =>
    ({
      status,
      rights: { push },
      may_deploy: push,
      workflows: workflows.map((s) => ({ status: s })),
    }) as unknown as PipelineSummary;
  const me = (admin: boolean, kind = 'session'): Whoami => ({ user: { id: 1, login: 'me', admin }, token: { kind } });

  it('has the metadata for who may push', () => {
    expect(pipelineMenu(p('success', ['success']), me(false))).toEqual({
      metadata: false,
      first: false,
      deploy: false,
    });
    expect(pipelineMenu(p('success', ['success'], true), me(false)).metadata).toBe(true);
  });

  it('deploys one that passed, where it is allowed', () => {
    expect(pipelineMenu(p('success', ['success'], true)).deploy).toBe(true);
    expect(pipelineMenu(p('success', ['success'])).deploy).toBe(false);
    for (const s of ['failure', 'running', 'blocked', 'killed'])
      expect(pipelineMenu(p(s, [s], true)).deploy, s).toBe(false);
  });

  it.each<[string, PipelineSummary, Whoami | undefined, boolean]>([
    ['something waits', p('running', ['success', 'pending']), me(true), true],
    ['all of it waits', p('pending', ['pending']), me(true), true],
    ['nothing waits', p('running', ['running']), me(true), false],
    ['it waits for an approval', p('blocked', ['pending']), me(true), false],
    ['it was canceled', p('killed', ['pending']), me(true), false],
    ['no admin', p('running', ['pending'], true), me(false), false],
    ['an admin by a token', p('running', ['pending']), me(true, 'personal'), false],
    ['not known who', p('running', ['pending']), undefined, false],
  ])('puts first: %s', (_, of, who, want) => expect(pipelineMenu(of, who).first).toBe(want));
});

it('says what putting first did', () => {
  expect(firstNote(3, 4518)).toBe('3 workflows of #4518 are first in the queue');
  expect(firstNote(1, 4518)).toBe('1 workflow of #4518 is first in the queue');
  expect(firstNote(0, 4518)).toBe('Nothing of it waits in the queue');
  expect(firstError(new HttpError(403, 'forbidden', 'x'))).toBe('Only an admin of the server puts a pipeline first.');
  expect(firstError(new HttpError(500, 'internal', 'internal error'))).toBe('Could not put it first: internal error.');
  expect(firstError(new TypeError('failed to fetch'))).toMatch(/^Could not reach the server/);
});

it('says why there is no metadata', () => {
  const of = (e: unknown) => metadataError('o/r', e);
  expect(of(new HttpError(403, 'forbidden', 'x'))).toBe('To download the metadata you need push access to o/r.');
  expect(of(new HttpError(500, 'internal', 'internal error'))).toBe('Could not download the metadata: internal error.');
  expect(of(new TypeError('failed to fetch'))).toMatch(/^Could not reach the server/);
});

it('names the files a menu gives, and the commands for them', () => {
  const p = { id: 7, repo: 'acme/tools/engine', number: 12 };
  expect(metadataFile(p)).toBe('engine-12-metadata.json');
  expect(metadataCommand(p)).toBe('woodpecker-cli exec --metadata-file engine-12-metadata.json');
  expect(logUrl(9)).toMatch(/\/api\/v2\/steps\/9\/log\/download$/);
  expect(logCurl(p, { id: 9, workflow: 'build', name: "it's a/b" }, 'https://ci.test')).toBe(
    'curl -fL -H "Authorization: Bearer $STRATIM_TOKEN" -o ' +
      String.raw`'engine-12-build-it'\''s a-b.log' https://ci.test` +
      logUrl(9),
  );
});
