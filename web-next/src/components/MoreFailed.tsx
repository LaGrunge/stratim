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

/** "+3" after the first failed step of a check; a screen reader is told the names of the others. */
export function MoreFailed({ names }: { names: readonly string[] | undefined }) {
  const more = names?.slice(1) ?? [];
  if (!more.length) return null;
  return (
    <>
      <span className="m" aria-hidden="true">
        +{more.length}
      </span>
      <span className="vh">, {more.join(', ')} failed</span>
    </>
  );
}
