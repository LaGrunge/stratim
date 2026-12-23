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

/** The contrast of the text of an element with what is behind it. */
export const contrast = (of: Locator) =>
  of.evaluate((el) => {
    const pen = document.createElement('canvas').getContext('2d', { willReadFrequently: true })!;
    const chain: Element[] = [];
    for (let e: Element | null = el; e; e = e.parentElement) chain.unshift(e);
    const draw = (color: string, alpha = 1) => {
      pen.globalAlpha = alpha;
      pen.fillStyle = color;
      pen.fillRect(0, 0, 1, 1);
    };
    const light = () => {
      const [r, g, b] = [...pen.getImageData(0, 0, 1, 1).data].map((v) => {
        const c = v / 255;
        return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
      });
      return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
    };
    chain.forEach((e) => draw(getComputedStyle(e).backgroundColor));
    const under = light();
    draw(
      getComputedStyle(el).color,
      chain.reduce((a, e) => a * Number(getComputedStyle(e).opacity), 1),
    );
    const text = light();
    return (Math.max(under, text) + 0.05) / (Math.min(under, text) + 0.05);
  });
