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

// Routes, code-based: one shell, a tiny pipelines list (to measure list →
// pipeline from cache) and the pipeline page.
import {
  createRootRouteWithContext,
  createRoute,
  createRouter,
  Outlet,
  redirect,
  notFound,
} from '@tanstack/react-router';
import type { QueryClient } from '@tanstack/react-query';
import { q } from './api/client';
import { Shell } from './pages/Shell';
import { PipelineList } from './pages/PipelineList';
import { PipelinePage } from './pages/PipelinePage';

interface Ctx {
  queryClient: QueryClient;
}

const rootRoute = createRootRouteWithContext<Ctx>()({
  component: () => (
    <Shell>
      <Outlet />
    </Shell>
  ),
});

const indexRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/',
  beforeLoad: () => {
    throw redirect({
      to: '/r/$owner/$repo',
      params: { owner: 'mariadb-corporation', repo: 'mariadb-columnstore-engine' },
    });
  },
});

export const listRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/r/$owner/$repo',
  loader: ({ context, params }) => context.queryClient.ensureQueryData(q.pipelines(`${params.owner}/${params.repo}`)),
  component: PipelineList,
});

export interface PipelineSearch {
  step?: number;
  L?: number;
}

const posInt = (v: unknown): number | undefined => {
  const n = typeof v === 'number' ? v : typeof v === 'string' ? Number(v) : NaN;
  return Number.isInteger(n) && n > 0 ? n : undefined;
};

export const pipelineRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: '/r/$owner/$repo/p/$number',
  validateSearch: (s: Record<string, unknown>): PipelineSearch => ({ step: posInt(s.step), L: posInt(s.L) }),
  loader: async ({ context, params }) => {
    const repo = `${params.owner}/${params.repo}`;
    const number = Number(params.number);
    // API v2 finds a pipeline by id; the URL has its number. The list,
    // usually cached already, maps one to the other.
    const page = await context.queryClient.ensureQueryData(q.pipelines(repo));
    const item = page.items.find((p) => p.number === number);
    if (!item) throw notFound();
    await context.queryClient.ensureQueryData(q.pipeline(item.id));
    return { id: item.id };
  },
  component: PipelinePage,
});

export function createAppRouter(queryClient: QueryClient) {
  return createRouter({
    routeTree: rootRoute.addChildren([indexRoute, listRoute, pipelineRoute]),
    context: { queryClient },
    defaultPreload: 'intent',
    // TanStack Query owns caching; the router only asks it
    defaultPreloadStaleTime: 0,
    defaultPendingMs: 400,
    scrollRestoration: false,
  });
}
