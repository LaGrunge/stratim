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

// Whether two causes tell of one failure, by their titles as the server makes them
// (server/explain: rules.go, generic.go). What is not sure is not told.
import type { Cause } from '../api/types';

export type Told = Pick<Cause, 'kind' | 'title'>;

/** What did not find a rule: the exit code, and the last line that looks like an error. */
const GUESS = 'exit';
/** Only that something failed. */
const NOTHING = [
  /^(exit code \d+|the step ended with status \w+)(, the log is empty)?$/,
  /^the step was killed by SIGKILL/,
  /^ctest: (tests failed|Errors while running CTest)/,
  // the lines a runner of commands ends on
  /: \[ELIFECYCLE\]|exit code:? \d+\.?$|\*\*\* \[.*\] error \d+$|not remade because of errors\.$|: npm (err!|error) /i,
];
/** The test that a title names. */
const TEST: Record<string, RegExp> = {
  mtr: /^MTR: (\S+\.\S+) failed(?=:| \(|$)/,
  gotest: /^go test: (.+?) failed(?=:| \(|$)/,
  gtest: /^gtest: (.+?) failed(?= at | \(|$)/,
  ctest: /^ctest: (.+?) failed \(/,
};

/** Of several failures a title names the first. */
const MORE = / \(\+\d+ more\)/;

/** undefined: it cannot be told, as of a port, a path or a line of code that is another one. */
export function isSame(a: Told, b: Told): boolean | undefined {
  if ([a, b].some(({ title }) => NOTHING.some((n) => n.test(title)))) return undefined;
  const bare = (t: string) => t.replace(MORE, '');
  if (a.kind === b.kind && bare(a.title) === bare(b.title)) return true;
  if (a.kind === GUESS || b.kind === GUESS) return undefined;
  if (a.kind !== b.kind) return false;
  // the test that the one names may be among those that the other only counts
  if (MORE.test(a.title) || MORE.test(b.title)) return undefined;
  const [x, y] = [a, b].map(({ kind, title }) => TEST[kind]?.exec(title)?.[1]);
  return x && y && x !== y ? false : undefined;
}
