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
import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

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

export default defineConfig({
  plugins: [guardApi(), react(), tailwindcss()],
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
  },
  test: {
    // unit tests only: tests/ holds the Playwright budget tests
    include: ['src/**/*.test.ts'],
  },
});
