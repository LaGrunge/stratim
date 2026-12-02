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

// A person as the mockups draw one: initials in a circle, its colour fixed
// per login (the user's own in the accent).

/** LaGrunge → LG, anna → AN, drrtuy → DR. */
export function initials(login: string | undefined): string {
  if (!login) return '';
  const parts = login.split(/[^A-Za-z0-9]+|(?<=[a-z])(?=[A-Z])/).filter(Boolean);
  const two = parts.length > 1 ? parts[0]![0]! + parts[1]![0]! : login.slice(0, 2);
  return two.toUpperCase();
}

/** One of four calm colours, the same for a login on every page. */
export function avatarTone(login: string): number {
  let h = 0;
  for (let i = 0; i < login.length; i++) h = (h * 31 + login.charCodeAt(i)) >>> 0;
  return 2 + (h % 3);
}

export function Avatar({ login, me, size }: { login: string | undefined; me?: string; size?: number }) {
  if (!login) return null;
  const cls = 'av' + (login === me ? '' : ' a' + avatarTone(login));
  return (
    <span
      className={cls}
      title={login}
      style={size ? { width: size, height: size, fontSize: Math.round(size * 0.4) } : undefined}
    >
      {initials(login)}
    </span>
  );
}
