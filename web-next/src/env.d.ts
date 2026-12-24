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

interface ImportMetaEnv {
  /** 1 to set the user-timing marks the budget tests read. */
  readonly VITE_PERF_MARKS?: string;
}

/** Of index.html: loads the page again, at most once a minute. */
declare function reloadOnce(): void;
/** Loads the page again if there is an error that wants it, still told (whenBack), and the server is there. */
declare function reopen(error: unknown, otherwise: () => void): void;
/** Calls again when the server, which was away (error.part), or the connection is back, and close on Escape, till the function it gives is called. */
declare function whenBack(error: unknown, again: () => void, close?: () => void): () => void;
