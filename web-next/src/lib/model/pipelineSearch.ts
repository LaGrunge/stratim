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

// The search params of the pipeline page:
//   ?step=ID        the open step (level 2)
//   &L=N or L=A-B   a line, or a range of lines, of its log
//   &tab=T         the tab of the step: tests or files
//   &file=N:OUT/P   a file of its outputs, read there: of attempt N, output OUT, path P
//   ?view=files     all files the steps left
//   ?view=config    the config it ran with; with &file=NAME that file of it, and &L=N a line there
//   ?workflow=PID   a workflow by its pid, as the forge's commit statuses link
//                   it: the page opens its leading failed step, else shows it
import { firstOf } from '../search';

export interface PipelineSearch {
  step?: number;
  /** "N" or "A-B" (A < B): one line or a range, as written in the URL */
  L?: string;
  workflow?: number;
  /** the open step's tab, when not its log */
  tab?: 'tests' | 'files';
  /** the file of its outputs that is read there (fileParam), or of the config; L is a line of it then */
  file?: string;
  /** what the page shows instead of the overview: all files, or the config */
  view?: 'files' | 'config';
}

export interface LineRange {
  from: number;
  to: number;
}

/** A positive integer: of a param given more than once, the first. */
export function posInt(raw: unknown): number | undefined {
  const v = firstOf(raw);
  const n = typeof v === 'number' ? v : typeof v === 'string' && /^\d+$/.test(v.trim()) ? Number(v) : NaN;
  return Number.isSafeInteger(n) && n > 0 ? n : undefined;
}

/** L=12 is line 12; L=40-12 is lines 12 to 40; anything else is none. */
export function parseLines(raw: unknown): LineRange | undefined {
  const v = firstOf(raw);
  const s = typeof v === 'number' ? String(v) : typeof v === 'string' ? v.trim() : '';
  const m = /^(\d+)(?:-(\d+))?$/.exec(s);
  if (!m) return undefined;
  const a = posInt(m[1]);
  const b = m[2] === undefined ? a : posInt(m[2]);
  if (a === undefined || b === undefined) return undefined;
  return spanLines(a, b);
}

/** The L of a range: "12" for one line, "12-40" for more. */
export function formatLines(r: LineRange): string {
  return r.from === r.to ? String(r.from) : `${r.from}-${r.to}`;
}

/** The range from an anchor line to another, either way round. */
export function spanLines(anchor: number, n: number): LineRange {
  return { from: Math.min(anchor, n), to: Math.max(anchor, n) };
}

export function validatePipelineSearch(s: Record<string, unknown>): PipelineSearch {
  const lines = parseLines(s.L);
  const file = firstOf(s.file) as string | undefined;
  return {
    step: posInt(s.step),
    // of a file as it is: its lines may be numbered from its end
    L: file ? (firstOf(s.L) as string) : lines && formatLines(lines),
    workflow: posInt(s.workflow),
    tab: s.tab === 'tests' || s.tab === 'files' ? s.tab : undefined,
    file,
    view: s.view === 'files' || s.view === 'config' ? s.view : undefined,
  };
}
