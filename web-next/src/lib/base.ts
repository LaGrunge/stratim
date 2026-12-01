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

// Where the app and the API live. The production build is made with the base
// /BASE_PATH/next/ and the Go server replaces the literal /BASE_PATH with its
// root path (empty, or e.g. /ci) in index.html and the assets as it serves
// them, so BASE_URL is the runtime base here: /next/ or /ci/next/. Dev and
// fixture builds use the base /.

/** The base of the app, with a trailing slash: "/", "/next/", "/ci/next/". */
export const APP_BASE: string = import.meta.env.BASE_URL;

/** The router's basepath: the app base without its trailing slash, "/" at the root. */
export const ROUTER_BASE = APP_BASE.replace(/\/+$/, '') || '/';

/** The server's root before api/, with a trailing slash: "/" or e.g. "/ci/". */
export const API_ROOT = apiRootOf(APP_BASE);

export function apiRootOf(base: string): string {
  return base.replace(/next\/$/, '');
}

/** A URL of the server's API from its path under the root, e.g. apiPath('api/v2/pipelines'). */
export function apiPath(path: string): string {
  return API_ROOT + path;
}
