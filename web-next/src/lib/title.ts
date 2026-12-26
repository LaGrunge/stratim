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

const APP = 'Stratim';

/** The title of the browser's tab, of what it tells. */
export function setTitle(...parts: (string | undefined)[]) {
  const title = parts.filter(Boolean).join(' · ');
  const whole = title.endsWith(APP) ? title : title ? `${title} · ${APP}` : APP;
  if (document.title !== whole) document.title = whole;
}
