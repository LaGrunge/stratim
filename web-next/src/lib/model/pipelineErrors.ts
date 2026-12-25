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

// The errors of a pipeline itself, not of its steps: its config did not
// parse or compile, a secret may not be used for its event, a field is
// deprecated. The summary tells them errors first.
import type { PipelineErrorView } from '../api/types';

/** Types of what the config says, rather than of the server. */
const CONFIG = new Set(['linter', 'compiler', 'deprecation', 'bad_habit']);

/** The pipeline has an error of its own that is not a warning: the server sets `error` exactly then. */
export function hasPipelineErrors(p: { error?: string }): boolean {
  return !!p.error;
}

/** How many warnings of its config the pipeline has, all of them, shown or not. */
export function pipelineWarnings(p: { warnings?: number }): number {
  return p.warnings ?? 0;
}

/**
 * How many errors and warnings the summary leaves out: it tells at most 20,
 * the errors first.
 */
export function hiddenErrors(p: { errors?: PipelineErrorView[]; errors_total?: number; warnings?: number }): {
  errors: number;
  warnings: number;
} {
  const { errors, warnings } = splitErrors(p);
  return {
    errors: Math.max(0, (p.errors_total ?? errors.length) - errors.length),
    warnings: Math.max(0, pipelineWarnings(p) - warnings.length),
  };
}

/** The errors and the warnings of a pipeline, apart. */
export function splitErrors(p: { errors?: PipelineErrorView[] }): {
  errors: PipelineErrorView[];
  warnings: PipelineErrorView[];
} {
  const all = p.errors ?? [];
  return { errors: all.filter((e) => !e.is_warning), warnings: all.filter((e) => e.is_warning) };
}

/** "Config errors" when they all are of the config, else "Pipeline errors"; one is an error. */
export function errorsTitle(errs: PipelineErrorView[]): string {
  const config = errs.length > 0 && errs.every((e) => CONFIG.has(e.type));
  return (config ? 'Config error' : 'Pipeline error') + (errs.length === 1 ? '' : 's');
}

/** Where in the config an error is: "file › field:line", or what of it is known. */
export function errorPlace(e: PipelineErrorView, line?: number): string {
  return [e.file, e.field].filter(Boolean).join(' › ') + (line ? ':' + line : '');
}

/** The tag of an error's type: its name, with words. */
export function errorTag(type: string): string {
  return type === 'bad_habit' ? 'bad habit' : type;
}
