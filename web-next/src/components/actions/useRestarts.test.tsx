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
import { expect, it, vi } from 'vitest';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderToStaticMarkup } from 'react-dom/server';
import type { Again } from '../../lib/model/mine';
import { useAgain, type RowAction } from './useRestarts';

vi.mock('../../lib/api/restart', () => ({ useLost: () => undefined }));

const again = (id: number): Again => ({ key: 'k', repo: 'o/r', id, failedOnly: true });
/** What a row tells of a restart, whose pipeline is id now. */
function shown(acted: RowAction, id: number, offers?: Again) {
  let is: RowAction | undefined;
  const Row = () => {
    is = useAgain(acted, id, offers, true).action;
    return null;
  };
  renderToStaticMarkup(
    <QueryClientProvider client={new QueryClient()}>
      <Row />
    </QueryClientProvider>,
  );
  return is;
}

it('tells of a restart only as long as the row is of the pipeline that was restarted', () => {
  const done: RowAction = { t: 'done', id: 6, number: 7 };
  expect(shown(done, 6, again(6))).toBe(done);
  // it runs: what is red is the same
  expect(shown(done, 6)).toBe(done);
  // it failed as well
  expect(shown(done, 7, again(7))).toBeUndefined();
  expect(shown({ t: 'error', id: 6, message: 'no' }, 7, again(7))).toBeUndefined();
});
