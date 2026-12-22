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

import type { Locator } from '@playwright/test';

/** A name with no place to break but in a word. */
export const LONG_NAME = 'nightly_columnstore_regression_every_suite_ubuntu26_04_enterprise_asan';

/**
 * The right edge of the text of an element as it is seen: of the letters, as
 * the box of an element says nothing of text that runs out of it, up to where
 * the element itself cuts them off.
 */
export const textRight = (l: Locator) =>
  l.evaluate((el) => {
    const range = document.createRange();
    range.selectNodeContents(el);
    const { right } = range.getBoundingClientRect();
    return getComputedStyle(el).overflowX === 'visible' ? right : Math.min(right, el.getBoundingClientRect().right);
  });
