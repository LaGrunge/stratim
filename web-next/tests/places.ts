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

import type { Page } from '@playwright/test';

/** The list of the places that have settings, beside the page from 960 px of window up. */
export const places = (page: Page) => page.getByRole('navigation', { name: 'Places of settings' });

/** Opens another one from it; name: of a repository without its owner. */
export const toPlace = (page: Page, name: string) =>
  places(page)
    .locator('a.row')
    .filter({ has: page.getByText(name, { exact: true }) })
    .click();

/** The sections of the open place: in that list, and over the page in a narrower window. */
export const sections = (page: Page) =>
  page.getByRole('navigation', { name: 'Sections' }).or(places(page).getByRole('list', { name: 'Sections' }));
