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

// Why something could not be read, as a sentence to put after what it was.

/** What the browsers say of a request with no answer, and of a file of the page that did not come. */
const NO_ANSWER = /failed to fetch|networkerror|load failed|dynamically imported|importing a module|preload css/i;

/** The reason of an error: a whole sentence, or two. */
export function reasonOf(error: unknown): string {
  const { message, status } = (error ?? {}) as { message?: string; status?: number };
  const said = (error instanceof Error ? (message ?? '') : String(error ?? '')).trim();
  // of an answer it is the server's own words
  if (!status && NO_ANSWER.test(said)) return 'The server cannot be reached.';
  if (!said) return status ? `The server answered ${status}.` : 'The reason is not known.';
  return said[0]!.toUpperCase() + said.slice(1) + (/[.!?…]$/.test(said) ? '' : '.');
}
