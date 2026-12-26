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

// People beside their pictures, and what else can stand in their place.
import { createContext, useContext } from 'react';
import { personKey, type Person } from '../lib/model/team';
import { Avatar } from './avatar';
import { Icon, type IconName } from './glyphs';
import './Names.css';

/** What the people of a screen are drawn with. */
export interface Told {
  me: string | undefined;
  now: number;
  /** the pictures by login: who is asked for a review is told with less than a person is */
  person: (login: string) => Pick<Person, 'avatar'> | undefined;
}
export const TeamContext = createContext<Told>({ me: undefined, now: 0, person: () => undefined });
export const useTold = () => useContext(TeamContext);

/** The picture of somebody whose name stands beside it. */
export function Face({ login, size }: { login: string; size: number }) {
  const { me, person } = useTold();
  return (
    <span className="face" aria-hidden="true">
      <Avatar login={login} me={me} size={size} src={person(login)?.avatar} />
    </span>
  );
}

/** In place of a picture where there is no person. */
export function Hole({ size = 28, icon = 'more' }: { size?: number; icon?: IconName }) {
  return (
    <span className="hole" style={{ width: size, height: size }} aria-hidden="true">
      <Icon name={icon} size={size > 24 ? 14 : 12} />
    </span>
  );
}

/** The login; the user's own by the word for it. */
export function useName(): (login: string) => string {
  const { me } = useTold();
  return (login) => (me && personKey(login) === personKey(me) ? 'you' : login);
}

export function Names({ logins, size = 16 }: { logins: readonly string[]; size?: number }) {
  const name = useName();
  return logins.map((l) => (
    <span key={l} className="nmi">
      <Face login={l} size={size} />
      <span title={l}>{name(l)}</span>
    </span>
  ));
}
