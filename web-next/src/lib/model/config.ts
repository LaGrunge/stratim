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

// The config of a pipeline on its page: its tabs, and where the errors are.
import type { ConfigFile, PipelineConfig, PipelineErrorView } from '../api/types';

/** How each file is called in its tab: by its last part, or whole where two end the same. */
export function tabNames(files: readonly Pick<ConfigFile, 'name'>[]): string[] {
  const last = files.map((f) => f.name.slice(f.name.lastIndexOf('/') + 1));
  return last.map((name, i) => (last.indexOf(name) === last.lastIndexOf(name) ? name : files[i]!.name));
}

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
  const at = c.places?.find((p) => p.file === e.file && p.field === (e.field ?? ''));
  return at && { file: at.name, line: at.line };
}

/** What is wrong at a line. */
export interface ConfigError {
  line: number;
  error: PipelineErrorView;
}

/** The errors and the warnings of a file, by its lines. */
export const errorsIn = (
  c: Pick<PipelineConfig, 'places'>,
  errors: readonly PipelineErrorView[] | undefined,
  file: string,
): ConfigError[] =>
  (errors ?? [])
    .flatMap((error) => {
      const at = spotOf(c, error);
      return at?.file === file && at.line ? [{ line: at.line, error }] : [];
    })
    .sort((a, b) => a.line - b.line || Number(!!a.error.is_warning) - Number(!!b.error.is_warning));

/** The file to show: the one asked for, or none when it is not there; asked for none, the first with an error, else the first. */
export function fileToShow(c: Pick<PipelineConfig, 'files' | 'places'>, asked?: string): ConfigFile | undefined {
  const named = (name?: string) => c.files.find((f) => f.name === name);
  return asked === undefined ? (named(c.places?.[0]?.name) ?? c.files[0]) : named(asked);
}
