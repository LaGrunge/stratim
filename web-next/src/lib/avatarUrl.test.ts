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
import { avatarUrl } from './avatarUrl';

describe('avatarUrl', () => {
  it("scales GitHub's picture to twice the size, keeping its version", () => {
    expect(avatarUrl('https://avatars.githubusercontent.com/u/6142941?v=4', 24)).toBe(
      'https://avatars.githubusercontent.com/u/6142941?v=4&s=48',
    );
  });
  it('overwrites a size already there', () => {
    expect(avatarUrl('https://avatars.githubusercontent.com/u/1?s=40&v=4', 12)).toBe(
      'https://avatars.githubusercontent.com/u/1?s=24&v=4',
    );
  });
  it("leaves other hosts' pictures as told", () => {
    const gitlab = 'https://secure.gravatar.com/avatar/abc?s=80&d=identicon';
    expect(avatarUrl(gitlab, 24)).toBe(gitlab);
    expect(avatarUrl('https://forge.example.test/avatars/anna', 24)).toBe('https://forge.example.test/avatars/anna');
  });
  it('gives none for what is not an absolute http(s) URL', () => {
    expect(avatarUrl(undefined, 24)).toBeUndefined();
    expect(avatarUrl('', 24)).toBeUndefined();
    expect(avatarUrl('/avatars/anna.png', 24)).toBeUndefined();
    expect(avatarUrl('not a url', 24)).toBeUndefined();
    expect(avatarUrl('javascript:alert(1)', 24)).toBeUndefined();
    expect(avatarUrl('data:image/png;base64,AAAA', 24)).toBeUndefined();
  });
});
