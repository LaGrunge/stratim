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

/// <reference types="vitest/config" />
import { writeFileSync } from 'node:fs';
import path from 'node:path';
import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import { tanstackRouter } from '@tanstack/router-plugin/vite';
import { pageCss } from './scripts/page-css.ts';

// /api goes to the fixture server by default (pnpm fixtures), or to a real
// Stratim server: STRATIM_URL=https://ci.example.com STRATIM_TOKEN=… pnpm dev
const target = process.env.STRATIM_URL ?? 'http://127.0.0.1:8787';
const token = process.env.STRATIM_TOKEN;

/**
 * The proxy adds the token: only for reads, and only for the page's own
 * requests. Anything else, e.g. a request another site makes the browser
 * send to localhost, is answered 403 before it reaches the proxy.
 */
function guardApi(): Plugin {
  return {
    name: 'stratim-guard-api',
    configureServer(server) {
      server.middlewares.use('/api', (req, res, next) => {
        const site = req.headers['sec-fetch-site'];
        const origin = req.headers.origin;
        const sameOrigin = !origin || origin === `http://${req.headers.host}`;
        const read = req.method === 'GET' || req.method === 'HEAD';
        if (read && sameOrigin && (site === undefined || site === 'same-origin' || site === 'none')) return next();
        res.statusCode = 403;
        res.setHeader('Content-Type', 'application/json');
        res.end(
          JSON.stringify({ error: { code: 'forbidden', message: 'the dev proxy serves same-origin reads only' } }),
        );
      });
    },
  };
}

/**
 * dist/.gitkeep is committed, so that the Go server compiles before the UI
 * is built (it embeds dist/); the build empties dist/, this puts it back.
 */
function keepGitkeep(): Plugin {
  let outDir = '';
  return {
    name: 'stratim-keep-gitkeep',
    apply: 'build',
    configResolved(config) {
      outDir = path.resolve(config.root, config.build.outDir);
    },
    closeBundle() {
      if (path.basename(outDir) === 'dist') writeFileSync(path.join(outDir, '.gitkeep'), '');
    },
  };
}

/**
 * The code of the pipeline page is read ahead, as a row of a list is pointed
 * at, and nearly all of it runs on the first opening. V8 would compile it one
 * function at a time then, in the middle of the transition; told so, it
 * compiles the file at once, as it loads. For this file only: it costs time
 * and memory where much of the code does not run. Browsers that do not know
 * the comment pass it by.
 */
const COMPILE_AT_ONCE = /\/routes\/r\.\$owner\.\$repo\.p\.\$number\.tsx/;
const HINT = '//# allFunctionsCalledOnLoad';
const compileHint = (chunk: { facadeModuleId: string | null }) =>
  COMPILE_AT_ONCE.test(chunk.facadeModuleId ?? '') ? HINT : '';

/** The hint counts in the first line only, where vite puts the list of what the chunk loads later: they change places. */
const hintFirst = (): Plugin => ({
  name: 'stratim:hint-first',
  apply: 'build',
  generateBundle: {
    order: 'post',
    handler(_, bundle) {
      for (const chunk of Object.values(bundle)) {
        if (chunk.type !== 'chunk' || !compileHint(chunk)) continue;
        const [list, hint, ...code] = chunk.code.split('\n');
        if (hint === HINT) chunk.code = [hint, list, ...code].join('\n');
      }
    },
  },
});

/** Has every import() of a part of the app go through readPart of index.html. */
const partsAgain = (): Plugin => ({
  name: 'stratim:parts-again',
  apply: 'build',
  transform: {
    filter: { id: /vite\/preload-helper\.js$/ },
    handler(code) {
      const own = code.replace('export const __vitePreload =', 'const readOnce =');
      if (own === code) this.error('the preload helper of vite has changed');
      return `${own};export const __vitePreload = (...a) => readPart(() => readOnce(...a));`;
    },
  },
});

/** Marks what the page cannot do without, for the script of index.html that looks after it. */
const markPage = (): Plugin => ({
  name: 'stratim:mark-page',
  transformIndexHtml: {
    order: 'post',
    handler: (html) => html.replace(/<(script type="module"(?=[^>]* src=)|link rel="stylesheet")/g, '<$1 data-page'),
  },
});

// The production build is served by the Go server at {root}/: it is made with
// the base /BASE_PATH/, and the server replaces the literal /BASE_PATH with its
// root path as it serves the files. Dev, the unit tests
// and the fixture build (FIXTURES=1: the budget tests, the screenshots) use /.
export default defineConfig(({ command }) => ({
  base: command === 'build' && process.env.FIXTURES !== '1' ? '/BASE_PATH/' : '/',
  plugins: [
    guardApi(),
    keepGitkeep(),
    pageCss(),
    hintFirst(),
    markPage(),
    partsAgain(),
    // file-based routes: src/routes → src/routeTree.gen.ts (committed, so tsc needs no build first)
    tanstackRouter({
      target: 'react',
      autoCodeSplitting: true,
      routesDirectory: './src/routes',
      generatedRouteTree: './src/routeTree.gen.ts',
      quoteStyle: 'single',
    }),
    react(),
    tailwindcss(),
  ],
  server: {
    port: 5173,
    host: '127.0.0.1',
    proxy: {
      '/api': {
        target,
        changeOrigin: true,
        headers: token ? { Authorization: `Bearer ${token}` } : undefined,
      },
    },
  },
  build: {
    target: 'es2023',
    sourcemap: true,
    // after the minifier, which drops comments
    rolldownOptions: { output: { postBanner: compileHint } },
  },
  test: {
    // days in words are those of the zone
    env: { TZ: 'UTC' },
    // unit tests only: tests/ holds the Playwright budget tests
    include: ['src/**/*.test.{ts,tsx}', 'scripts/**/*.test.ts'],
  },
}));
