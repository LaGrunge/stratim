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

// The Config sheet of a pipeline: its tabs, what it says of a restart, and where the
// errors are.
import type { ConfigFile, PipelineConfig, PipelineErrorView } from '../api/types';

/** How each file is called in its tab: by its last part, or whole where two end the same. */
export function tabNames(files: readonly Pick<ConfigFile, 'name'>[]): string[] {
  const last = files.map((f) => f.name.slice(f.name.lastIndexOf('/') + 1));
  return last.map((name, i) => (last.indexOf(name) === last.lastIndexOf(name) ? name : files[i]!.name));
}

/** The line on top of the config of a restart. */
export function comparedWords(c: Pick<PipelineConfig, 'restart_of'>): string | undefined {
  const was = c.restart_of;
  return was && (was.same ? `The same as in #${was.number}` : `Differs from #${was.number}`);
}

/** Whether a file is not as in the pipeline before. */
export const changed = (c: Pick<PipelineConfig, 'restart_of'>, name: string): boolean =>
  !!c.restart_of?.changed?.includes(name);

/** The files of the pipeline before that this one does not have. */
export const gone = (c: Pick<PipelineConfig, 'files' | 'restart_of'>): string[] =>
  (c.restart_of?.changed ?? []).filter((name) => !c.files.some((f) => f.name === name));

/** A line of a file of the config, as an address names it. */
export interface ConfigSpot {
  file: string;
  line?: number;
}

/** Where an error is in the config; none when no line of it is known. */
export function spotOf(
  c: Pick<PipelineConfig, 'places'>,
  e: Pick<PipelineErrorView, 'file' | 'field'>,
): ConfigSpot | undefined {
  const at = c.places?.find((p) => p.file === e.file && p.field === e.field);
  return at && { file: at.name, line: at.line };
}

/** #config, #config=<file> or #config=<file>:<line>: the sheet, open there. */
export const configHash = (at?: ConfigSpot): string =>
  '#config' + (at ? `=${encodeURIComponent(at.file)}${at.line ? ':' + at.line : ''}` : '');

/** What an address asks for of the sheet: nothing, the sheet, or a place in it. */
export function parseConfigHash(hash: string): { at?: ConfigSpot } | undefined {
  const m = /^#config(?:=([^:]+)(?::([1-9]\d{0,6}))?)?$/.exec(hash);
  if (!m) return undefined;
  if (!m[1]) return {};
  try {
    return { at: { file: decodeURIComponent(m[1]), ...(m[2] && { line: Number(m[2]) }) } };
  } catch {
    return {}; // no text
  }
}

/** The file to show: the one asked for, else the first with an error, else the first. */
export function fileToShow(c: Pick<PipelineConfig, 'files' | 'places'>, at?: ConfigSpot): ConfigFile | undefined {
  const named = (name?: string) => c.files.find((f) => f.name === name);
  return named(at?.file) ?? named(c.places?.[0]?.name) ?? c.files[0];
}
