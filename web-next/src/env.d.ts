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
  /** The repository / leads to, owner/name. */
  readonly VITE_DEFAULT_REPO?: string;
  /** 1 to set the user-timing marks the budget tests read. */
  readonly VITE_PERF_MARKS?: string;
}
