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

// Search params as people write them: ?repo=a/b,c/d&status=failure&step=12,
// not the router's default JSON. Every value is parsed as a string; a key
// given more than once is kept as the array of its values, in order. Each
// route's validateSearch turns them into its types: a list param splits each
// value on commas and takes them all (?event=push&event=cron is
// ?event=push,cron); a scalar param takes the first value (?branch=a&branch=b
// is ?branch=a), as URLSearchParams.get does, and never joins them: a value
// may hold a comma.

export function parseSearch(search: string): Record<string, unknown> {
  const out: Record<string, string | string[]> = {};
  for (const [k, v] of new URLSearchParams(search.startsWith('?') ? search.slice(1) : search)) {
    const was = out[k];
    out[k] = was === undefined ? v : Array.isArray(was) ? [...was, v] : [was, v];
  }
  return out;
}

/** The value of a scalar param: of a key given more than once, the first. */
export function firstOf(v: unknown): unknown {
  return Array.isArray(v) ? v[0] : v;
}

export function stringifySearch(search: Record<string, unknown>): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(search)) {
    if (v === undefined || v === null || v === '') continue;
    if (Array.isArray(v)) {
      if (v.length) p.set(k, v.join(','));
    } else p.set(k, String(v));
  }
  // commas and slashes read better unescaped, and are safe in a query
  const s = p.toString().replace(/%2C/gi, ',').replace(/%2F/gi, '/');
  return s ? '?' + s : '';
}
