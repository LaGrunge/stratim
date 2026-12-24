# U0 spike: the pipeline page on React 19 + TanStack + Tailwind 4

The question: can the candidate stack hold the speed budgets of the new UI on its hardest screen?
The screen: the pipeline page of a 215-step pipeline (6 workflows × ~36 steps, 3 failed with
causes, 1 killed, 1 passed on retry, 4 skipped), live over one SSE stream, with a step's log of
4.2M lines ("300 MB") opened at its cause.

**Answer: yes, with room to spare. Keep the stack.** Every budget is met on the production build
with the CPU slowed 4×; the only one that was ever over (list → pipeline, 107 ms) came under after
one fix (below), and the JS is at 64% of its budget with the whole page in one chunk.

## Measured

Production build (`pnpm build:fixtures`: the production build plus the user-timing marks the tests
read), fixture server on localhost, headless Chromium 1920×1080, CPU throttled ×4 through CDP
(`Emulation.setCPUThrottlingRate`). Runs of `pnpm test:budgets` before and after the review fixes;
the table gives the range. Sizes from `pnpm size` (size-limit on the normal build, no marks).

| Budget                                                | Limit                   | Measured                                                             | Verdict |
| ----------------------------------------------------- | ----------------------- | -------------------------------------------------------------------- | ------- |
| JS of the first screen, gzip                          | ≤ 200 KB                | 127 KB (one chunk: React, Router, Query, Virtual, app)               | met     |
| CSS, gzip                                             | ≤ 15 KB                 | 6.5 KB (Tailwind preflight + utilities + the A+ components)          | met     |
| Requests before content (not static assets)           | ≤ 2                     | 2: `/api/v2/pipelines?repo=` (number → id), `/api/v2/pipelines/{id}` | met     |
| First contentful paint, pipeline page, 215 steps      | — (asked to record)     | 284–320 ms; content painted 275–310 ms                               | —       |
| List → pipeline from cache                            | ≤ 100 ms                | 78–81 ms first visit (summary preloaded on hover), 34–37 ms revisit  | met     |
| A failed step shows its cause after its SSE event     | ≤ 1 s                   | 51–89 ms                                                             | met     |
| Open the log at the cause of the "300 MB" log         | ≤ 300 ms                | 150–165 ms; a minimap jump to line 1 of 4.2M: 40–46 ms               | met     |
| Scroll the 215-step tree                              | 60 fps, no task > 50 ms | 60 fps, 0 long tasks                                                 | met     |
| Scroll the log through pages it has to fetch          | 60 fps, no task > 50 ms | 60 fps, 0 long tasks                                                 | met     |
| Fonts (not a budget; Golos Text + Inconsolata, woff2) | —                       | 57 KB, 2 files, preloaded                                            | —       |

How each is measured (`tests/budgets.spec.ts`; the app sets User Timing marks in `src/perf.ts`):

- **Content**: the mark set once the page's first commit is painted (`requestAnimationFrame` then
  a task); the requests counted are the `/api/` resource entries started before the commit.
  `explain` for the excerpt of the cause card starts after it, and the cause's title is already
  in the content (from the step's `cause`, G2).
- **List → pipeline**: from the click on the list row to the pipeline page painted. TanStack
  Router preloads a route on intent (hover), so the summary is in the TanStack Query cache.
- **Cause after the event**: from the `step.failed` frame arriving to the cause's title rendered,
  on the live pipeline #4519 whose fixture fails a step and sends `step.explained` 700 ms later.
  The page asks `explain` for the leading failed step at once, so the number is the client's
  explain round trip plus a render; on a real server it is that server's explain time, which reads
  the log (≤ 10 s by its own timeout). The test also checks that the summary was read once: the
  events patched it in place.
- **Log at cause**: from the click on "Open log at cause" to the cause line painted with its text.
- **Scrolling**: 60 wheel steps on the tree and on the list of pull requests, 90 on the log (which
  fetches ~14 pages of 200 lines on the way), one step a frame. Held to a budget is the CPU time of
  the main thread per frame, over that of the page at rest: ≤ 14 ms with the CPU 4× slower. Frames
  come every 16.7 ms or not at all, so their percentile jumps from 16.8 to 33.3 by a few dropped
  frames, which a busy machine does to any page; the frames a second are only compared with main's.
  Long tasks are counted by `PerformanceObserver` (checked to report a 120 ms busy loop). The tests
  also check that the lists really scrolled, that the log fetched its pages on the way and has text
  in the middle of the window.
- **Keyboard**: j/k/Enter/Esc in the tree, Enter folding a workflow, k stopping at the top, `f`
  focusing the filter, keys typed in the filter not moving the tree, Esc there only leaving it.

## What was hard, and what it took

1. **A log of millions of lines does not fit a scroll container.** Browsers cap an element's height
   near 33.5M px; 4.2M lines × 22 px is 92M. TanStack Virtual (and any virtualizer over native
   scrolling) needs that height. The log view keeps its own position in line space and draws only
   the ~45 rows on screen; the wheel (batched once per frame), the keys and the minimap move it, and
   the minimap is the scrollbar. Lines come in pages of 200 from the log window API through
   TanStack Query (cached, deduplicated, one page each side prefetched). The tree, 215–1000 rows,
   uses TanStack Virtual as intended.
2. **One `toLocaleString` cost 31 ms.** Its first call loads ICU data; with 4× throttling that
   pushed list → pipeline to 107 ms. Found with a CDP CPU profile; a regex grouping replaced it
   (`num()` in `src/model/pipeline.ts`). Lesson for U1: no `Intl` on the first render path, or
   warm it in idle time.
3. **Opening at the cause is one round trip, not two.** The log view needs the line count (`log/meta`)
   before it can lay out; the page holding the cause line is asked for in the same tick, so both
   answers arrive together.
4. **Number → id.** URLs carry the pipeline's number (`/r/:owner/:repo/p/:number`) but API v2 reads
   a pipeline by id. The page maps one to the other through `GET /api/v2/pipelines?repo=` (cached
   from the list), which is the second request before content on a cold load, and fails for a
   pipeline older than the newest 100.
5. **Which cause leads.** Grouping failed steps by cause title and leading with the surest cause
   shared by the most steps (then the earliest) puts the MTR mismatch on 2 steps before the gtest
   failure, as the mockup has it. That needs every failed step's cause up front: the G2 `cause` on
   steps. Without it (fixture `NO_CAUSE=1`) the page calls explain for one step only, and leads
   with the first failure in run order until `step.explained` events fill in the rest.
6. **Live updates without re-rendering 215 rows.** Events are queued and applied once per frame to
   the cached summary with structural sharing (only the changed workflow and step objects are new);
   rows are memoised on their step object and only running rows take the 1 s clock.
7. **No event lost to the read of a summary.** A summary read while events arrive may be older
   than them: the events of a pipeline whose summary is being read are held and applied, those
   after its `event_id`, once it is in. An event naming a workflow or step the summary does not
   have, or `pipeline.started` / `pipeline.blocked`, reads the summary again instead of guessing;
   a reset, a frame that does not parse, or more than 5000 waiting events read everything again.
   A closed stream reopens from the last event with backoff; a retried step's last run is cleared.
   The stream is one object made with what it depends on (`createLiveStream`), owned by the
   router's context and tested without a browser (`src/live/*.test.ts`).

## Recommendation

**Keep React 19 + TypeScript + Vite + TanStack Router/Query/Virtual + Tailwind 4.** It met every
budget at 4× CPU throttling with margins of 36% (JS), 57% (CSS), 20% (list → pipeline, the
tightest), 45% (log at cause), and a full frame budget while scrolling. TanStack Query's cache is
what makes list → pipeline and the log pages cheap; TanStack Router's intent preloading is what
makes the first visit fast; `setQueryData` is a good fit for patching summaries from SSE.

What to change for U1:

- **Tailwind**: keep it for tokens (`@theme inline` over CSS variables, so a theme switch is one
  attribute) and layout utilities, but most of the A+ look is component CSS ported from the
  mockups; don't force it into utility strings. Import only `preflight` and `utilities` (no default
  theme), as here.
- **Router**: code-based routes were enough for 3 routes; switch to file-based routing with the
  Vite plugin once there are ~10, for typed links and automatic code splitting per route.
- **Code splitting**: one chunk of 126 KB is fine now; split per route in U1 so that the budget
  stays per first screen as screens are added.
- **Types**: generate them. The server publishes Swagger 2.0 (`cmd/server/openapi`), which
  openapi-typescript does not read; either emit OpenAPI 3 from the server (swag v2 or a conversion
  step in `make generate-openapi`) or derive TS types from `cmd/server/testdata/api-v2.contract.json`.
  The types here are hand-written from the Go structs.
- **Budgets in CI (U4)**: CI already runs the typecheck, format check, unit tests, build and
  `size-limit` of web-next on its changes; the Playwright tests run in ~15 s and join it in U4,
  where the timing thresholds need slack on shared runners (run 3×, take the median).

## Risks for U1

- **API gaps**: no lookup of a pipeline by repo and number (wanted:
  `GET /api/v2/pipelines?repo=&number=` or `/api/v2/repos/{owner}/{name}/pipelines/{number}`).
  Until then the page reads the list again and follows at most 5 more pages (600 pipelines)
  before "not found", which costs requests on deep links to old pipelines;
  no attempts, step history (the "Last 20 runs" strip), tests, artifacts, changes since the last
  passing run, or log error density for the minimap (the minimap shows explain's causes only).
- **G2 `cause` on steps** is assumed for "cause in the first content"; until it lands the leading
  cause can be the wrong one, as above.
- **Live logs**: a running step's log meta and last page are read again every 3 s, and all its
  pages once it ends; pages of ended steps are final. That is polling: U2 wants a tail (SSE or
  `wait` on the log).
- **Auth for SSE**: EventSource sends cookies only; against a server with token auth the dev proxy
  adds a read-scope token to the page's own GET requests. The new UI on the server's own origin
  uses the session cookie, as `web/` does.
- **The fixture's hello id**: kept, as the server writes it (`id:` of hello is where the stream
  goes on from: the cursor given, or the newest event); pings carry no id in the fixture.
- **The log view scrolls itself**: no native momentum scrolling or scrollbar; text selection across
  rows that leave the screen and the browser's find (Ctrl F) do not work the native way. Grep
  covers find; selection and copying a range need their own design in U2.
- **Measured on localhost**: network latency is not in these numbers. On the real server a cold
  pipeline page is 2 round trips plus the API time; list → pipeline and scrolling do not touch the
  network when cached.

## U1 must

- Split `styles.css` into CSS per component, next to the component.
- Split `src/` into routes, components and lib (with file-based routes, above).
- Generate the TS types of API v2 from `cmd/server/testdata/api-v2.contract.json` (or OpenAPI 3).
- Get from the server: a pipeline by repo and number; attempts; the last runs of a step; tests;
  artifacts; changes since the last passing run.
- Narrow the event stream: the spike streams every event of the repository at `debug`; the page
  wants its open pipeline at `debug` and the rest at `notice` (two filters, or one stream per page
  type).

Fonts: `public/fonts/` is made from `@fontsource-variable/golos-text` and
`@fontsource-variable/inconsolata` 5.3.0 with fontTools (Inconsolata instanced at width 110,
weights 400–700; both subset to Latin-1 and a few punctuation marks), OFL.

## Stubbed or missing in the spike

Restart / Compare / Brief for an agent / Open PR keyboard shortcuts (buttons only), the attempt
switcher (one attempt), the History / Tests / Timing / Artifacts / Environment tabs, "Runs of this
pull request" and "Changed since the last passing run", the Errors filter (it steps through
explain's causes), regex in grep (plain text, next match below), the collapsible 56 px rail and
Ctrl K, light-theme polish (Porcelain and Linen are token sets only), and the logo.
