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
// Where a login leads back to, and where the page of the login is.
import { APP_BASE, apiPath } from './base';

/** The page of the login, which leads back to where the browser is; to the first page nothing needs to lead. */
export function loginUrl({
  pathname,
  search,
  hash,
}: Pick<Location, 'pathname' | 'search' | 'hash'> = location): string {
  const back = pathname + search + hash;
  return apiPath('login') + (back === APP_BASE ? '' : '?' + new URLSearchParams({ return_to: back }).toString());
}

/** The state of a login goes to the forge and back in an address: maxReturnTo of the server. */
const MOST = 4096;

/**
 * The address a login may lead to: of this server, under its root path; none for any other. What
 * the server refuses (returnTo) is refused here too, and the pages of the login itself.
 */
export function ownAddress(asked: unknown, base = APP_BASE, origin = location.origin): string | undefined {
  if (typeof asked !== 'string' || asked.length > MOST) return undefined;
  // a browser reads a \ as a /, passes over a line break, and takes what comes after two slashes for a host
  if (!/^\/(?!\/)/.test(asked) || /[\x00-\x20\x7f\\]/.test(asked)) return undefined;
  let path: string;
  try {
    const url = new URL(asked, origin);
    if (url.origin !== origin) return undefined;
    path = decodeURIComponent(url.pathname);
    decodeURIComponent(url.search + url.hash);
  } catch {
    return undefined;
  }
  if (path.startsWith('//') || /(^|\/)\.\.?(\/|$)/.test(path) || !(path + '/').startsWith(base)) return undefined;
  if (/^(login|logout|authorize)(\/|$)/.test(path.slice(base.length))) return undefined;
  return asked;
}
