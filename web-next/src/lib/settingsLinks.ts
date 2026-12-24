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

export const repoSettingsLink = (repo: string, section?: string, setting?: string) => ({
  to: '/r/$owner/$repo/settings/{-$section}' as const,
  params: { ...repoParams(repo), section },
  hash: setting,
});

export const orgSettingsLink = (org: string, section?: string) => ({
  to: '/o/$org/settings/{-$section}' as const,
  params: { org, section },
});
