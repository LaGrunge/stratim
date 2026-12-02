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

import { describe, expect, it } from 'vitest';
import { AROUND_AFTER, AROUND_BEFORE, aroundLines, aroundWindow } from './around';

const PAGE = 200;
/** Page p of a log of total lines. */
const page = (p: number, total = 10_000) => {
  const lines = [];
  for (let n = p * PAGE + 1; n <= Math.min(total, (p + 1) * PAGE); n++) lines.push({ n, text: 'line ' + n });
  return { lines };
};
const excerpt = [{ n: 7, text: 'the excerpt' }];

describe('the window around a cause', () => {
  it('starts at line 1, not before', () => {
    expect(aroundWindow(1, PAGE)).toEqual({ from: 1, to: 1 + AROUND_AFTER, pages: [0] });
  });
  it('spans two pages across a page edge', () => {
    expect(aroundWindow(196, PAGE)).toEqual({ from: 196 - AROUND_BEFORE, to: 196 + AROUND_AFTER, pages: [0, 1] });
    expect(aroundWindow(200, PAGE)!.pages).toEqual([0, 1]);
    expect(aroundWindow(201, PAGE)!.pages).toEqual([0, 1]);
    expect(aroundWindow(220, PAGE)!.pages).toEqual([1]);
  });
  it('is none without a line', () => {
    expect(aroundWindow(undefined, PAGE)).toBeUndefined();
    expect(aroundWindow(0, PAGE)).toBeUndefined();
  });
});

describe('the lines shown', () => {
  it('are the window from the pages, the cause among them', () => {
    const w = aroundWindow(200, PAGE)!;
    const lines = aroundLines(w, 200, [page(0), page(1)], excerpt);
    expect(lines.map((l) => l.n)).toEqual(Array.from({ length: AROUND_BEFORE + AROUND_AFTER + 1 }, (_, i) => 196 + i));
  });
  it('are the excerpt while a page is read, or when it could not be', () => {
    const w = aroundWindow(201, PAGE)!;
    expect(aroundLines(w, 201, [page(0), undefined], excerpt)).toEqual(excerpt);
    expect(aroundLines(w, 201, [page(0)], excerpt)).toEqual(excerpt);
  });
  it('end with the log when it ends inside the window', () => {
    const w = aroundWindow(990, PAGE)!;
    expect(w.pages).toEqual([4]);
    const lines = aroundLines(w, 990, [page(4, 993)], excerpt);
    expect(lines.map((l) => l.n)).toEqual([986, 987, 988, 989, 990, 991, 992, 993]);
  });
  it('are the excerpt when the log does not have the line', () => {
    const w = aroundWindow(1500, PAGE)!;
    expect(aroundLines(w, 1500, [page(7, 1003)], excerpt)).toEqual(excerpt);
  });
});
