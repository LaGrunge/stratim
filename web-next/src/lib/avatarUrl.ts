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
  const key = size + ' ' + src;
  if (made.has(key)) return made.get(key);
  const url = make(src, size);
  // a page draws the same few people many times, and lists draw them again on every tick
  if (made.size >= MAX_MADE) made.clear();
  made.set(key, url);
  return url;
}

/** URLs made, by size and source: parsing a URL on every render of every row is not free. */
const made = new Map<string, string | undefined>();
const MAX_MADE = 500;

function make(src: string, size: number): string | undefined {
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
