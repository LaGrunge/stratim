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

// Where the settings are, as the router's Link and navigate take it. None of a
// section leads to all of them; a setting is brought into view.
import { repoParams } from './model/pipelines';
import type { Level } from './model/settings';

/** In the address of the agents of an organization: whether it takes others too. */
export const ONLY = 'only';

export const repoSettingsLink = (repo: string, section?: string, setting?: string) => ({
  to: '/r/$owner/$repo/settings/{-$section}' as const,
  params: { ...repoParams(repo), section },
  hash: setting,
});

export const orgSettingsLink = (org: string, section?: string, setting?: string) => ({
  to: '/o/$org/settings/{-$section}' as const,
  params: { org, section },
  hash: setting,
});

export const ownSettingsLink = (level: 'you' | 'server', section?: string, setting?: string) => ({
  to: '/settings/$level/{-$section}' as const,
  params: { level, section },
  hash: setting,
});

/** name: of the repository or the organization. */
export const settingsLink = (level: Level, name: string, section?: string, setting?: string) =>
  level === 'repo'
    ? repoSettingsLink(name, section, setting)
    : level === 'org'
      ? orgSettingsLink(name, section, setting)
      : ownSettingsLink(level, section, setting);
