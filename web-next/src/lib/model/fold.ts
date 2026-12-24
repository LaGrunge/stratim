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

/** How many that wait for the user's approval are shown at first: the rest is not to be far below. */
const FOLD = 10;

/** Those of them that are shown: all, once unfolded or when only a few more would be hidden. */
export const folded = <T>(all: readonly T[], unfolded: boolean): readonly T[] =>
  unfolded || all.length <= FOLD + 2 ? all : all.slice(0, FOLD);
