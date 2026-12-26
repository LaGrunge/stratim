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

/** So long the rows wait for the branches and the runs to approve, which would move them. */
const LATE_MS = 300;

/** How much of it is left when the pull requests were answered at that time. */
export const lateLeft = (answered: number) => (answered ? answered + LATE_MS - Date.now() : LATE_MS);
