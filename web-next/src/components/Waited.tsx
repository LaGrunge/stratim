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

// How long something waits. One that waits long is marked, and the longer the
// more: framed, then filled (markOf of lib/model/team).
import { ageWords, type Mark } from '../lib/model/team';
import { dayTime } from '../lib/model/days';
import { shortAge } from '../lib/time';
import './Waited.css';

export function Waited({ since, mark, now, id }: { since: string | undefined; mark: Mark; now: number; id?: string }) {
  if (!since) return <span id={id} className="age" />;
  const from = 'since ' + dayTime(since);
  return (
    <span
      id={id}
      className={'age' + (mark && ' ' + mark)}
      role="img"
      aria-label={`waits ${ageWords(since, now)}, ${from.split(',')[0]}`}
      title={from}
    >
      {shortAge(since, now)}
    </span>
  );
}
