# web-next — U0 spike of the new Stratim UI

The hardest screen of the new UI, the pipeline page of a 215-step pipeline with live events and a
log of millions of lines, built on the candidate stack to measure it against the speed budgets.
Results and the stack decision: [SPIKE.md](SPIKE.md).

Stack: React 19, TypeScript (strict), Vite, TanStack Router, TanStack Query, TanStack Virtual,
Tailwind 4 (theme tokens as CSS variables), pnpm, Node ≥ 24. It does not touch `web/` or its build,
and CI does not build it yet.

## Run it with fixtures

```bash
cd web-next
pnpm install
pnpm fixtures          # the fixture API on :8787 (keep it running)
pnpm dev               # http://localhost:5173, /api proxied to the fixtures
```

Open <http://localhost:5173/r/mariadb-corporation/mariadb-columnstore-engine/p/4518> (a failed
pipeline of 215 steps), or `/p/4519` (a running one: the fixture server moves a step on every
400 ms and fails one step on rocky9-arm64, whose cause follows 700 ms later). The list of the
repository is `/r/mariadb-corporation/mariadb-columnstore-engine`.

Keys on an open step: `j`/`k` move in the tree, `Enter` opens, `Esc` closes the panel, `f` the
step filter, `/` the grep box. The rail switches the four themes (Graphite is the polished one).

The fixture server (`fixtures/server.ts`, plain Node, no dependencies) answers the API v2 routes
the page uses: `GET /api/v2/pipelines?repo=`, `/api/v2/pipelines/{id}`,
`/api/v2/steps/{id}/explain`, `/api/v2/steps/{id}/log` (from, lines, max_bytes, grep, around),
`/api/v2/steps/{id}/log/meta`, and `/api/v2/events` (hello, replay by `Last-Event-ID`, reset,
pings). Its logs are made up line by line on request: the "300 MB" log of
`rocky9-arm64 › mtr: columnstore/bugfixes` has 4.2M lines and is never stored. Environment:
`PORT`, `LIVE_TICK_MS`, `NO_CAUSE=1` (summaries without the step causes, so the page has to call
explain), and `POST /__fixture/reset` starts the live pipeline again.

## Run it against a server

```bash
STRATIM_URL=https://stratim.example.net STRATIM_TOKEN=<personal access token> pnpm dev
```

Vite proxies `/api` there and adds the token (EventSource cannot send headers itself). The route
takes the repository's full name and the pipeline's number; API v2 finds pipelines by id, so the
page looks the number up in the repository's newest 100 pipelines (see SPIKE.md, risks).

## Budgets

```bash
pnpm build             # tsc + vite build into dist/
pnpm size              # size-limit: JS ≤ 200 KB gzip, CSS ≤ 15 KB gzip, fonts
pnpm test:budgets      # Playwright, production build + fixture server, CPU slowed 4× via CDP
```

The first `pnpm test:budgets` needs `pnpm exec playwright install chromium`. Each test prints
`BUDGET <name> <value> (budget <limit>)`; the app sets User Timing marks (`src/perf.ts`) that the
tests read, so the same numbers show in a browser's performance panel.

Screenshots for comparison with the mockups (fixture server with `--static dist` running):

```bash
pnpm serve:fixtures &
node tests/screenshots.ts <out dir> http://127.0.0.1:8787 graphite
```

## Layout

| Path                    | What                                                                 |
| ----------------------- | -------------------------------------------------------------------- |
| `src/api/`              | API v2 types (hand-written from the Go structs) and the typed client |
| `src/live/events.ts`    | the one EventSource per tab; events patch cached summaries in place  |
| `src/model/pipeline.ts` | counts, attention groups, the flattened tree, formatting             |
| `src/pages/`            | shell, pipeline list, pipeline page, navigator, step panel, log view |
| `src/styles.css`        | the four themes as CSS variables, Tailwind layers, the A+ components |
| `public/fonts/`         | Golos Text and Inconsolata (width 110 instance), latin subsets, OFL  |
| `fixtures/`             | the fixture server and its synthetic ColumnStore-shaped data         |
| `tests/budgets.spec.ts` | the budget tests                                                     |
