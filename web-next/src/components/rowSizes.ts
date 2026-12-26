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

// About how high the rows of the lists are, before they are drawn and
// measured: how far a list scrolls follows from it, and a wrong one makes the
// scroll bar jump. tests/phone-lists.spec.ts compares them with the drawn ones.
import type { Layout } from '../lib/layout';

/** From here up a row of Pipelines has its columns on a tablet too (PipelinesPhone.css). */
const COLUMNS = '(width >= 1000px)';

/** more: what is added by the cause of a failure. */
export const PIPELINE_ROW: Record<Layout, { row: number; more: number }> = {
  wide: { row: 61, more: 21 },
  tablet: { row: 90, more: 26 },
  phone: { row: 138, more: 82 },
};

/** details: what an open row adds; head: the tabs and the names of the columns, which stay over the rows. */
export const PULL_ROW: Record<Layout, { row: number; details: number; head: number }> = {
  wide: { row: 61, details: 320, head: 82 },
  tablet: { row: 76, details: 550, head: 90 },
  phone: { row: 178, details: 940, head: 58 },
};

export const pipelineRow = (layout: Layout) =>
  PIPELINE_ROW[layout === 'tablet' && matchMedia(COLUMNS).matches ? 'wide' : layout];
