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

import { createRootRouteWithContext, Outlet, useRouterState } from '@tanstack/react-router';
import { ROUTER_BASE } from '../lib/base';
import type { RouterCtx } from '../lib/context';
import { Shell } from '../components/shell/Shell';
import { NotFound } from '../components/notfound/NotFound';

export const Route = createRootRouteWithContext<RouterCtx>()({
  component: Root,
  notFoundComponent: () => <NotFound />,
});

/** Their pages have no menu: nobody may be signed in yet, and what the menu reads would lead away from them. */
const BARE = ['/login', '/cli/auth'];

function Root() {
  const bare = useRouterState({
    select: ({ location: { pathname } }) =>
      BARE.some((path) => [path, ROUTER_BASE.replace(/\/+$/, '') + path].includes(pathname.replace(/\/+$/, ''))),
  });
  if (bare) return <Outlet />;
  return (
    <Shell>
      <Outlet />
    </Shell>
  );
}
