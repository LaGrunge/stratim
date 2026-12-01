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
// not the router's default JSON. Every value is parsed as a string; each
// route's validateSearch turns them into its types (lists split on commas).

export function parseSearch(search: string): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const [k, v] of new URLSearchParams(search.startsWith('?') ? search.slice(1) : search)) {
    const was = out[k];
    // a repeated key joins as a list, like a comma-separated one
    out[k] = was === undefined ? v : `${String(was)},${v}`;
  }
  return out;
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
