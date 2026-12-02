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

// The URL of a person's picture as the API tells it (author_avatar,
// avatar_url), made fit for the size it is drawn at. The forges' own rules
// stay here, beside the API, not in the components.

/** Hosts that scale a picture by the s= parameter, in pixels. */
const SCALED_BY_S = new Set(['avatars.githubusercontent.com']);

/**
 * The picture's URL for a size in CSS pixels: GitHub's scaled to twice it,
 * for sharp pixels, other hosts' as told. Undefined for anything that is not
 * an absolute http(s) URL: the person is then drawn as initials.
 */
export function avatarUrl(src: string | undefined, size: number): string | undefined {
  if (!src) return undefined;
  let u: URL;
  try {
    u = new URL(src);
  } catch {
    return undefined;
  }
  if (u.protocol !== 'https:' && u.protocol !== 'http:') return undefined;
  if (!SCALED_BY_S.has(u.hostname)) return src;
  u.searchParams.set('s', String(Math.round(size * 2)));
  return u.toString();
}
