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
// What the queue tells of itself where it is not open. Apart from queue.ts,
// which only its section reads.
import type { QueueView } from '../api/types';
import { count } from '../format';
import type { Mark, Summary } from './settings';

export function queueMark(q: QueueView | undefined): Mark | undefined {
  if (!q) return undefined;
  if (q.paused) return { text: 'paused', bad: true };
  return q.waiting ? { text: `${q.waiting} wait${q.waiting === 1 ? 's' : ''}`, plain: true } : undefined;
}

export const waitWord = (n: number) => (n ? `${count(n, 'workflow')} ${n === 1 ? 'waits' : 'wait'}` : 'nothing waits');

export function queueSum(q: QueueView | undefined): Summary | undefined {
  if (!q) return undefined;
  const { agents, running, waiting } = q;
  return [
    q.paused ? 'The queue is paused.' : 'The queue runs.',
    `${agents ? count(agents, 'agent') : 'No agent'} at work, ${count(running, 'workflow')} ${running === 1 ? 'runs' : 'run'}, ${waitWord(waiting)}. Only admins of the server see this page.`,
  ];
}
