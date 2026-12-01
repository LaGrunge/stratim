# web-next — the new Stratim UI (U1: shell and pipelines list; the U0 spike pipeline page)

The hardest screen of the new UI, the pipeline page of a 215-step pipeline with live events and a
log of millions of lines, built on the candidate stack to measure it against the speed budgets.
Results and the stack decision: [SPIKE.md](SPIKE.md).

Stack: React 19, TypeScript (strict), Vite, TanStack Router, TanStack Query, TanStack Virtual,
Tailwind 4 (theme tokens as CSS variables), Vitest, Playwright, pnpm, Node ≥ 24. It does not touch
`web/` or its build. CI (`.woodpecker/web.jsonnet`, on changes to `web-next/`) runs its typecheck,
format check, unit tests, build and size budgets; the Playwright speed budgets join CI in U4.
Dependencies are installed under the same policy as `web/` (`pnpm-workspace.yaml`: no build
scripts, releases at least a day old).

## Run it with fixtures

```bash
cd web-next
pnpm install
pnpm fixtures          # the fixture API on :8787 (keep it running)
pnpm dev:fixtures      # http://127.0.0.1:5173, /api proxied to the fixtures
```

Open <http://127.0.0.1:5173/pipelines>: the pipelines of two repositories over a week (running,
queued, finished), filters in the URL (`?repo=a/b,c/d&branch=&event=&author=&status=&scope=`,
scopes `mine`, `failed-today`, `default`, `crons`), updated live from the event stream. A row
opens the pipeline page, e.g. `/r/mariadb-corporation/mariadb-columnstore-engine/p/4518` (a
failed pipeline of 215 steps), or `/p/4519` (a running one: the fixture server moves a step on
every 400 ms and fails one step on rocky9-arm64, whose cause follows 700 ms later).

Keys: `Ctrl K` or `/` jump to a screen, repository or pipeline number. On the list, `j`/`k` move
the selection, `Enter` opens it, `f` the filters. On an open step: `j`/`k` move in the tree,
`Enter` opens, `Esc` closes the panel, `f` the step filter, `/` the grep box. The theme menu
(the user row of the rail) switches Graphite, Espresso, Porcelain and Linen; the repositories in
scope (above it) are what a list shows when its URL names none: the user's own from
`GET /api/v2/repos` (the first 20, the one of the newest pipeline first) until others are picked
there. The theme and a picked scope are kept in localStorage. "Default branches" keeps the pushes
and crons of each repository's default branch, as the API tells it.
Only Pipelines is built in U1; the other screens of the rail say which step brings them.

The fixture server (`fixtures/server.ts`, plain Node, no dependencies) answers the API v2 routes
the pages use: `GET /api/v2/repos` (`limit`), `/api/v2/pipelines` (`repo`, `status` and `event` repeated or comma-separated,
`branch`, `author`, `number` with one repo, `cursor`, `limit`), `/api/v2/pipelines/{id}`,
`/api/v2/whoami`, `/api/v2/steps/{id}/explain`, `/api/v2/steps/{id}/log` (from, lines, max_bytes,
grep, around), `/api/v2/steps/{id}/log/meta`, and `/api/v2/events` (`min_severity`, default
notice, `focus_pipeline` at debug, `repo`; hello, replay by `Last-Event-ID`, reset, pings; hello's
id is where the stream goes on from, as the server's). Its logs are made up line by line on
request: the "300 MB" log of `rocky9-arm64 › mtr: columnstore/bugfixes` has 4.2M lines and is
never stored. Environment: `PORT`, `LIVE_TICK_MS`, `NO_CAUSE=1` (summaries without the step
causes, so the page has to call explain), `ROOT_PATH` (with `--static`: serve a production build
at `{ROOT_PATH}/next/`, replacing `/BASE_PATH` as the Go server does). `POST /__fixture/reset`
starts the live pipeline again; `POST /__fixture/create?repo=` adds a pipeline (created, then
started a second later).

The tab holds one event stream: at `notice` for the lists (a pipeline event patches its row,
then that pipeline alone is read again by `repo` + `number`, batched, at most once a second), and
reopened with `focus_pipeline` when a pipeline page opens, from the older of its cursor and the
summary's, so that the page gets its pipeline's events at debug. Going back to the list keeps it.

## Run it against a server

```bash
STRATIM_URL=https://stratim.example.net STRATIM_TOKEN=<bot token with the read scope> pnpm dev
```

Use a [bot token](../docs/docs/20-usage/96-bot-tokens.md) with only the `read` scope, restricted
to the repositories you look at. Vite listens on 127.0.0.1 and proxies `/api` there, adding the
token (EventSource cannot send headers itself) to GET and HEAD requests of the page itself only;
any other request to `/api` is answered 403. The route takes the repository's full name and the
pipeline's number; API v2 finds pipelines by id, so the page takes the id from a cached list, or
asks `GET /api/v2/pipelines?repo=…&number=N`.

## API types

`src/lib/api/generated.ts` is generated from the server's frozen contract
(`cmd/server/testdata/api-v2.contract.json`) by `scripts/gen-types.ts` (Node, prettier only):

```bash
pnpm gen:types           # after the contract changes
pnpm gen:types --check   # CI (next-gen-types-check): fails if the file is stale
```

The contract marks no property required; `src/lib/api/types.ts` holds thin aliases that say which
ones the server always sends.

## Served by the server under `/next/`

The server embeds `web-next/dist` (the Go package in `webnext.go`, as `web/` has `web.go`) and
serves it at `{root}/next/` beside the old UI at `{root}/`, where `{root}` is the server's root
path (the path of `WOODPECKER_HOST`, e.g. `/ci` of `https://example.net/ci`, else `""`). `make build-ui`, the release workflow and
`scripts/build_images.sh` build it. `dist/.gitkeep` is committed (the build puts it back after it
empties `dist/`), so the Go build compiles without a build of the UI; the server then answers
`{root}/next/` with 404.

The contract between the build and the server:

- **Placeholder.** The production build is made with Vite `base: '/BASE_PATH/next/'`. The server
  replaces every `/BASE_PATH` in the text files it serves (`.html`, `.js`, `.mjs`, `.css`,
  `.json`, `.map`, `.webmanifest`, `.svg`, `.txt`) with `{root}`, as it does for the old UI;
  binary files (fonts, images) are served as they are. So the URLs Vite writes into
  `index.html`, the chunks and the CSS (`url(...)` of the fonts) come out right for any root.
  `pnpm dev` keeps `base: '/'` (Vite's `command === 'serve'`).
- **Base at runtime.** The app reads `import.meta.env.BASE_URL`, which the build writes in as
  `/BASE_PATH/next/` and the server turns into `{root}/next/`: the router's `basepath` is it
  without the trailing slash, and the server's root, for the API, is it without `next/`:
  `const root = import.meta.env.BASE_URL.replace(/next\/$/, '')`, then
  `fetch(root + 'api/v2/pipelines?…')` and `new EventSource(root + 'api/v2/events?…')`. Vite
  puts the base before the absolute paths of `index.html` and of the CSS (`/fonts/…` becomes
  `/BASE_PATH/next/fonts/…`), not before those in the code: there no path is written absolute
  (`/api/…`, `/fonts/…`), a file of `public/` is `BASE_URL + 'fonts/…'`.
- **Routes and caching.** Files under `assets/` (Vite's hashed names) are answered with
  `Cache-Control: public, max-age=31536000, immutable`, and 404 when missing. Any other file that
  is in `dist/` (e.g. `fonts/…` of `public/`) is answered with `no-cache` and an `ETag`. Every
  other path under `{root}/next/` is a route of the app: `index.html` with `no-cache` and an
  `ETag`. `{root}/next` redirects to `{root}/next/`.
- **The session.** It is the same origin as the old UI: the session cookie of a login there
  authenticates the API calls (`credentials: 'same-origin'`); `{root}/web-config.js` tells the
  user and the CSRF token, as for the old UI.
- **Fixtures.** `pnpm build:fixtures` builds with `base: '/'` and the perf marks into
  `dist-fixtures/` (git-ignored), never into `dist/`, and `pnpm serve:fixtures` serves it from the
  fixture server. `scripts/build_images.sh --skip-ui` refuses a `dist/` that is not a production
  build (its `index.html` must have `/BASE_PATH/next/`).

## Budgets

```bash
pnpm test              # Vitest: the event layer and the lists, the models, the log pages, the number lookup
pnpm size              # builds, then size-limit: JS ≤ 200 KB gzip, CSS ≤ 15 KB gzip, fonts
pnpm test:budgets      # Playwright: builds with marks, serves it with the fixtures, CPU slowed 4×
```

Both `size` and `test:budgets` build first, so they never measure a stale `dist/`. The first
`pnpm test:budgets` needs `pnpm exec playwright install chromium`. Each test prints
`BUDGET <name> <value> (budget <limit>)`. The app sets the User Timing marks the tests read
(`src/lib/perf.ts`) only in the build for them (`pnpm build:fixtures`, `VITE_PERF_MARKS=1`, base
`/`, in `dist-fixtures/`); a normal build has none.

Screenshots for comparison with the mockups (the list, the pipeline page, or both):

```bash
pnpm build:fixtures && pnpm serve:fixtures &
node tests/screenshots.ts <out dir> http://127.0.0.1:8787 graphite,espresso,porcelain,linen list
```

## Layout

| Path                     | What                                                                                |
| ------------------------ | ----------------------------------------------------------------------------------- |
| `src/routes/`            | file-based routes (TanStack Router plugin → `src/routeTree.gen.ts`, committed)      |
| `src/components/`        | shell (rail, Jump to, scope, theme), pipelines list, pipeline page; CSS beside each |
| `src/lib/api/`           | generated API v2 types, their aliases, the typed client, number → id                |
| `src/lib/live/stream.ts` | the one EventSource per tab; events patch cached summaries in place                 |
| `src/lib/live/apply.ts`  | applying events to a summary (pure)                                                 |
| `src/lib/live/lists.ts`  | keeping the cached lists current from the events                                    |
| `src/lib/model/`         | the pipeline page's model; the list's filters, sections, selection                  |
| `src/styles/global.css`  | the four themes as CSS variables, Tailwind layers, base and atoms                   |
| `public/`                | the logo; Golos Text and Inconsolata (width 110), latin subsets, OFL                |
| `fixtures/`              | the fixture server and its synthetic data (two repositories, a week)                |
| `scripts/gen-types.ts`   | the generator of the API types                                                      |
| `src/**/*.test.ts`       | the unit tests (Vitest)                                                             |
| `tests/budgets.spec.ts`  | the budget tests (Playwright)                                                       |
