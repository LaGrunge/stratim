# web-next — U0 spike of the new Stratim UI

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

Open <http://127.0.0.1:5173/r/mariadb-corporation/mariadb-columnstore-engine/p/4518> (a failed
pipeline of 215 steps), or `/p/4519` (a running one: the fixture server moves a step on every
400 ms and fails one step on rocky9-arm64, whose cause follows 700 ms later). The list of the
repository is `/r/mariadb-corporation/mariadb-columnstore-engine`.

Keys on an open step: `j`/`k` move in the tree, `Enter` opens, `Esc` closes the panel, `f` the
step filter, `/` the grep box. The rail switches the four themes (Graphite is the polished one).

The fixture server (`fixtures/server.ts`, plain Node, no dependencies) answers the API v2 routes
the page uses: `GET /api/v2/pipelines?repo=`, `/api/v2/pipelines/{id}`,
`/api/v2/steps/{id}/explain`, `/api/v2/steps/{id}/log` (from, lines, max_bytes, grep, around),
`/api/v2/steps/{id}/log/meta`, and `/api/v2/events` (hello, replay by `Last-Event-ID`, reset,
pings; hello's id is where the stream goes on from, as the server's). Its logs are made up line by line on request: the "300 MB" log of
`rocky9-arm64 › mtr: columnstore/bugfixes` has 4.2M lines and is never stored. Environment:
`PORT`, `LIVE_TICK_MS`, `NO_CAUSE=1` (summaries without the step causes, so the page has to call
explain), and `POST /__fixture/reset` starts the live pipeline again.

## Run it against a server

```bash
STRATIM_URL=https://stratim.example.net STRATIM_TOKEN=<bot token with the read scope> pnpm dev
```

Use a [bot token](../docs/docs/20-usage/96-bot-tokens.md) with only the `read` scope, restricted
to the repositories you look at. Vite listens on 127.0.0.1 and proxies `/api` there, adding the
token (EventSource cannot send headers itself) to GET and HEAD requests of the page itself only;
any other request to `/api` is answered 403. The route takes the repository's full name and the
pipeline's number; API v2 finds pipelines by id, so the page looks the number up in the
repository's pipeline list, following at most 5 more pages (see SPIKE.md, risks).

## Served by the server under `/next/`

The server embeds `web-next/dist` (the Go package in `webnext.go`, as `web/` has `web.go`) and
serves it at `{root}/next/` beside the old UI at `{root}/`, where `{root}` is the server's root
path (the path of `WOODPECKER_HOST`, e.g. `/ci` of `https://example.net/ci`, else `""`). `make build-ui`, the release workflow and
`scripts/build_images.sh` build it; the Go build needs `dist/` to exist, so without a build make a
dummy one as CI does: `mkdir -p dist && echo test > dist/index.html`.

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
- **Fixtures.** `pnpm build:fixtures` and `serve:fixtures` serve `dist/` from the fixture server:
  either build them with `base: '/'`, or have the fixture server replace `/BASE_PATH` with `""`
  and serve the app under `/next/` as the server does.

## Budgets

```bash
pnpm test              # Vitest: the event layer, the model, the log pages, the number lookup
pnpm size              # builds, then size-limit: JS ≤ 200 KB gzip, CSS ≤ 15 KB gzip, fonts
pnpm test:budgets      # Playwright: builds with marks, serves it with the fixtures, CPU slowed 4×
```

Both `size` and `test:budgets` build first, so they never measure a stale `dist/`. The first
`pnpm test:budgets` needs `pnpm exec playwright install chromium`. Each test prints
`BUDGET <name> <value> (budget <limit>)`. The app sets the User Timing marks the tests read
(`src/perf.ts`) only in the build for them (`pnpm build:fixtures`, `VITE_PERF_MARKS=1`); a normal
build has none.

Screenshots for comparison with the mockups:

```bash
pnpm build:fixtures && pnpm serve:fixtures &
node tests/screenshots.ts <out dir> http://127.0.0.1:8787 graphite
```

## Layout

| Path                    | What                                                                 |
| ----------------------- | -------------------------------------------------------------------- |
| `src/api/`              | API v2 types (hand-written from the Go structs) and the typed client |
| `src/live/stream.ts`    | the one EventSource per tab; events patch cached summaries in place  |
| `src/live/apply.ts`     | applying events to a summary (pure)                                  |
| `src/model/pipeline.ts` | counts, attention groups, the flattened tree, formatting             |
| `src/pages/`            | shell, pipeline list, pipeline page, navigator, step panel, log view |
| `src/styles.css`        | the four themes as CSS variables, Tailwind layers, the A+ components |
| `public/fonts/`         | Golos Text and Inconsolata (width 110 instance), latin subsets, OFL  |
| `fixtures/`             | the fixture server and its synthetic ColumnStore-shaped data         |
| `src/**/*.test.ts`      | the unit tests (Vitest)                                              |
| `tests/budgets.spec.ts` | the budget tests (Playwright)                                        |
