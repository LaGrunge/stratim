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

import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { Tabs } from './Tabs';

describe('Tabs', () => {
  const stops = (value: string) => {
    const tabs = [
      ['log', 'Log'],
      ['tests', 'Tests'],
    ] as const;
    const h = renderToStaticMarkup(<Tabs<string> label="Of it" value={value} tabs={tabs} onPick={() => {}} />);
    return [...h.matchAll(/aria-selected="(\w+)"[^>]*tabindex="(-?\d)"/g)].map((m) => [m[1], m[2]].join(' '));
  };
  it('the tab chosen is the stop of the Tab key; of one that is gone, the first', () => {
    expect(stops('tests')).toEqual(['false -1', 'true 0']);
    expect(stops('files')).toEqual(['false 0', 'false -1']);
  });
});
