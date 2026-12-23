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

// The cause line of a pipeline that did not run: its own error, where a
// pipeline that ran tells the cause of its first failed step. Shared by the
// rows of Pipelines and Actions.
import { Glyph } from './glyphs';

export function StoppedCause({
  error,
  word = 'did not run',
  glyph = false,
}: {
  error: string;
  word?: string;
  glyph?: boolean;
}) {
  return (
    <>
      {glyph && <Glyph kind="fail" size={12} />}
      <span className="cl">{word}</span>
      <span className="mono why ph-clamp">{error}</span>
    </>
  );
}
