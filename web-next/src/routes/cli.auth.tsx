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
import { CliAuth } from '../components/cli/CliAuth';

/** The address `setup` of the CLI opens: /cli/auth?port= */
export const Route = createFileRoute('/cli/auth')({
  validateSearch: (s: Record<string, unknown>): { port?: string } => {
    const port = firstOf(s.port);
    return port === undefined ? {} : { port: String(port) };
  },
  component: function CliAuthRoute() {
    return <CliAuth asked={Route.useSearch().port} />;
  },
});
