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

/** The host of a forge's URL. */
function hostOf(url: string | undefined): string | undefined {
  try {
    return new URL(url ?? '').hostname || undefined;
  } catch {
    return undefined;
  }
}

const KNOWN: [string, (host: string) => boolean][] = [
  // its own host, or one of a company named for it: github.example.net
  ['GitHub', (h) => h === 'github.com' || h.endsWith('.github.com') || h.startsWith('github.')],
  ['GitLab', (h) => h.includes('gitlab')],
  ['Codeberg', (h) => h === 'codeberg.org'],
  ['Forgejo', (h) => h.includes('forgejo')],
  ['Gitea', (h) => h.includes('gitea')],
  ['Bitbucket', (h) => h.includes('bitbucket')],
];

/** The forge's name from one of its URLs; its host when it is not one this client knows; undefined without a URL. */
export function forgeName(url: string | undefined): string | undefined {
  const host = hostOf(url);
  return host && (KNOWN.find(([, is]) => is(host))?.[0] ?? host);
}
