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

import { createFileRoute } from '@tanstack/react-router';
import { firstOf } from '../lib/search';
import { Login, type LoginSearch } from '../components/login/Login';

const KEYS = ['error', 'error_description', 'error_uri', 'login', 'return_to', 'signed_out'] as const;

/** Where the server leads who is not signed in, and whose sign-in failed. */
export const Route = createFileRoute('/login')({
  validateSearch: (s: Record<string, unknown>): LoginSearch =>
    Object.fromEntries(KEYS.map((k) => [k, firstOf(s[k])]).filter(([, v]) => typeof v === 'string' && v)),
  component: function LoginRoute() {
    return <Login {...Route.useSearch()} />;
  },
});
