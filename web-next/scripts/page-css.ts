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

// The rule of the stylesheets, checked as they are built. The CSS of a screen
// comes with its code and stays after the screen is left, so a rule that
// begins with a bare .row or .tt would restyle every screen opened later.
// Hence: each rule of a screen begins with the root class of the screen, each
// rule of a shared part with a class of the part, and what the screens share
// is in styles/global.css.
import type { Plugin } from 'vite';

/** The root class of each screen, by its folder in src/components. It names nothing else. */
export const SCREENS: Record<string, string> = {
  actions: 'act',
  flakes: 'fk',
  main: 'mn',
  pipeline: 'ppl',
  pipelines: 'pls',
  pull: 'pull',
  pulls: 'pulls',
  soon: 'soon',
  stats: 'stats',
};

/** What the rules of the shared parts begin with. */
const PARTS: Record<string, RegExp> = {
  'Hint.css': /^how$/,
  'Panel.css': /^(panel|ph|tabs)$/,
  'Report.css': /^rp-/,
  'Segments.css': /^segs$/,
  'charts/charts.css': /^(dc|spk)(-|$)/,
  'filters/filters.css': /^(filter-bar|find|fl|fb-.+)$/,
  'shell/JumpTo.css': /^jump(-|$)/,
};
/** Loaded with the first page, before any screen: as good as global.css. */
const ALWAYS = 'shell/Shell.css';

/** What is wrong with a stylesheet, by its path in src/components; empty when nothing is. */
export function cssFaults(file: string, css: string): string[] {
  if (file === ALWAYS) return [];
  const root = SCREENS[file.split('/')[0]!];
  const own = root ? { test: (c: string) => c === root } : PARTS[file];
  if (!own) return [`${file}: name its screen or its part in scripts/page-css.ts`];
  const others = Object.values(SCREENS).filter((c) => c !== root);
  const faults: string[] = [];
  for (const { head, line } of rules(css)) {
    const at = `${file}:${line}: ${head}`;
    if (head.startsWith('@')) {
      if (!/^@(layer|media|container|supports)\b/.test(head)) faults.push(`${at}: its name is global, so is its place`);
      continue;
    }
    for (const s of split(head)) {
      if (!classes(first(s)).some((c) => own.test(c)))
        faults.push(`${at}: must begin with ${root ? '.' + root : 'a class of its part'}`);
      const alien = classes(s).find((c) => others.includes(c));
      if (alien) faults.push(`${at}: .${alien} is the root of another screen`);
    }
  }
  return faults;
}

/** The heads of the rules and of the at-rules around them; what is nested in a rule is under it already. */
function* rules(css: string): Generator<{ head: string; line: number }> {
  // comments become blanks, so that the lines stay where they are
  const text = css.replace(/\/\*[\s\S]*?\*\//g, (c) => c.replace(/[^\n]/g, ' '));
  let from = 0;
  let depth = 0;
  /** The depth inside the rule being passed over. */
  let inside = Infinity;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (c === '{') {
      depth++;
      if (depth <= inside) {
        const raw = text.slice(from, i);
        const head = raw.trim().replace(/\s+/g, ' ');
        const start = from + raw.length - raw.trimStart().length;
        yield { head, line: text.slice(0, start).split('\n').length };
        if (!/^@(layer|media|container|supports)\b/.test(head)) inside = depth;
      }
    } else if (c === '}') {
      if (depth === inside) inside = Infinity;
      depth--;
    }
    if (c === '{' || c === '}' || c === ';') from = i + 1;
  }
}

/** The selectors of a list, by the commas outside of brackets. */
function split(list: string): string[] {
  const out: string[] = [''];
  let depth = 0;
  for (const c of list) {
    if (c === '(') depth++;
    if (c === ')') depth--;
    if (c === ',' && !depth) out.push('');
    else out[out.length - 1] += c;
  }
  return out.map((s) => s.trim());
}

/** The first compound of a selector, after what it says of the theme or the rail. */
const first = (s: string) =>
  s
    .replace(/^:root(\[[^\]]*\]|:is\([^)]*\))*\s+/, '')
    .split(/[\s>+~]/)[0]!
    .replace(/\(.*/, '');

const classes = (s: string) => [...s.matchAll(/\.([\w-]+)/g)].map((m) => m[1]!);

/** Fails the build, and shows the fault over the page in dev. */
export function pageCss(): Plugin {
  return {
    name: 'stratim-page-css',
    enforce: 'pre',
    transform: {
      filter: { id: /\/src\/components\/[^?]+\.css/ },
      handler(code, id) {
        const faults = cssFaults(id.replace(/^.*\/src\/components\//, '').replace(/\?.*$/, ''), code);
        if (faults.length) this.error(faults.join('\n'));
      },
    },
  };
}
