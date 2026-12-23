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

// first: it declares the order of the CSS layers every component's CSS goes into
import './styles/global.css';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { RouterProvider } from '@tanstack/react-router';
import { createAppRouter } from './router';
import { api } from './lib/api/client';
import { createListLive } from './lib/live/lists';
import { createRollupLive } from './lib/live/rollups';
import { createLiveStream } from './lib/live/stream';
import { mark } from './lib/perf';
import { watchSheets } from './lib/sheets';

// the app's code starts: the budget of a page painted from a snapshot is timed from here
mark('app:start');

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      // the event stream keeps summaries and lists fresh; a refetch is the exception
      staleTime: 30_000,
      refetchOnWindowFocus: false,
      retry: 1,
    },
  },
});

const rollups = createRollupLive(queryClient);
const lists = createListLive({ qc: queryClient, fetchOne: (repo, number) => api.pipelineByNumber(repo, number) });

/** The tab's one event stream (EventSource sends the session cookie of the same origin). */
const live = createLiveStream({
  qc: queryClient,
  openSource: (url) => new EventSource(url),
  onEvent: (ev) => {
    if (ev.type === 'step.failed' && ev.step_id) mark('sse:step.failed:' + ev.step_id);
  },
  onBatch: (evs) => {
    lists.apply(evs);
    rollups.apply(evs);
  },
});

// it hears of a step in the history before the router, as it captures; older browsers go by the order alone
watchSheets(() => router.history.location);
const router = createAppRouter(queryClient, live);

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
);
