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

import { flushPromises, mount } from '@vue/test-utils';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ref } from 'vue';
import { createI18n } from 'vue-i18n';

import en from '~/assets/locales/en.json';
import type { Repo } from '~/lib/api/types';

import Extensions from './Extensions.vue';
import General from './General.vue';

const updateRepo = vi.fn<(id: number, fields: Partial<Repo>) => Promise<unknown>>();

vi.mock('~/compositions/useApiClient', () => ({
  default: () => ({ updateRepo, getSignaturePublicKey: async () => 'key' }),
}));
vi.mock('~/compositions/useAuthentication', () => ({ default: () => ({ user: { admin: true } }) }));
vi.mock('~/compositions/useConfig', () => ({ default: () => ({ defaultConfigPaths: [], rootPath: '' }) }));
vi.mock('~/compositions/useNotifications', () => ({ default: () => ({ notify: vi.fn(), notifyError: vi.fn() }) }));
vi.mock('~/compositions/useWPTitle', () => ({ useWPTitle: vi.fn() }));
vi.mock('~/store/repos', () => ({ useRepoStore: () => ({ loadRepo: vi.fn() }) }));

const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } });

const repo = (): Partial<Repo> => ({
  id: 7,
  full_name: 'org/one',
  config_file: '',
  timeout: 60,
  visibility: 'public' as Repo['visibility'],
  require_approval: 'forks' as Repo['require_approval'],
  trusted: { network: false, volumes: false, security: false },
  approval_allowed_users: [],
  allow_pr: true,
  allow_deploy: false,
  cancel_previous_pipeline_events: ['push', 'pull_request'] as Repo['cancel_previous_pipeline_events'],
  cancel_previous_default_branch: false,
  netrc_trusted: [],
  config_extension_endpoint: '',
  config_extension_netrc: false,
  secret_extension_endpoint: 'https://secrets.example.test',
  secret_extension_netrc: false,
});

async function mountForm(form: 'general' | 'extensions') {
  const wrapper = mount(form === 'general' ? General : Extensions, {
    global: { plugins: [i18n], provide: { repo: ref(repo()) }, stubs: { 'router-link': true } },
  });
  await flushPromises();
  return {
    wrapper,
    save: async () => {
      updateRepo.mockClear();
      await wrapper.find('form').trigger('submit');
      await flushPromises();
      expect(updateRepo).toHaveBeenCalledTimes(1);
      return updateRepo.mock.calls[0][1];
    },
  };
}

// The server sets each field it is sent: one nobody changed is to stay inherited.
describe('the forms of the settings of a repository', () => {
  beforeEach(() => updateRepo.mockResolvedValue({}));

  it('general: sends only what was changed', async () => {
    const { wrapper, save } = await mountForm('general');
    expect(await save()).toEqual({});
    await wrapper.find('input[type="number"]').setValue('90');
    expect(await save()).toEqual({ timeout: 90 });
  });

  it('general: what was changed within a field is sent with it', async () => {
    const { wrapper, save } = await mountForm('general');
    const volumes = i18n.global.t('repo.settings.general.trusted.volumes.volumes');
    const label = wrapper.findAll('label').find((l) => l.text() === volumes)!;
    await wrapper.find(`#${label.attributes('for')}`).trigger('click');
    expect(await save()).toEqual({ trusted: { network: false, volumes: true, security: false } });
  });

  it('extensions: sends only what was changed since the last save', async () => {
    const { wrapper, save } = await mountForm('extensions');
    await wrapper.findAll('input[type="text"]')[0].setValue('https://config.example.test');
    expect(await save()).toEqual({ config_extension_endpoint: 'https://config.example.test' });
    expect(await save()).toEqual({});
  });
});
