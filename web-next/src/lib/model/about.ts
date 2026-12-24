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

/** ~1h 8m, ~46m */
export function about(s: number): string {
  const m = Math.max(1, Math.round(s / 60));
  return m >= 60 ? `~${Math.floor(m / 60)}h ${m % 60}m` : `~${m}m`;
}

/** ~7s, ~1h 7m: a step may take less than a minute */
export const nearly = (s: number) => (s < 60 ? `~${Math.max(1, Math.round(s))}s` : about(s));
