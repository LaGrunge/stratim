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
// The version of the server, and since when it runs.
import { queryOptions, useQuery } from '@tanstack/react-query';
import { get } from '../../lib/api/client';
import type { Meta } from '../../lib/api/generated';
import { useClock } from '../../lib/hooks';
import { agoLong } from '../../lib/model/days';
import { Unread } from '../Unread';
import { SectionHead } from './Frame';
import './Queue.css';

const metaQ = queryOptions({
  queryKey: ['meta'],
  queryFn: ({ signal }) => get<Meta>('api/v2/meta', signal),
  // another version may answer by the time it is looked at again
  staleTime: 0,
  retry: false,
});

export default function About() {
  const read = useQuery(metaQ);
  const now = useClock(30_000);
  const { version, started_at, url } = read.data?.server ?? {};
  return (
    <section>
      <SectionHead title="About">What this server is.</SectionHead>
      {read.data ? (
        <dl className="card abt">
          <dt>Version</dt>
          <dd>
            <code>{version || 'not told'}</code>
          </dd>
          {started_at && (
            <>
              <dt>Started</dt>
              <dd title={new Date(started_at).toLocaleString('en-GB')}>{agoLong(started_at, now)}</dd>
            </>
          )}
          {url && (
            <>
              <dt>Address</dt>
              <dd>{url}</dd>
            </>
          )}
        </dl>
      ) : read.error && !read.isFetching ? (
        <Unread title="The version could not be read." error={read.error} onRetry={() => void read.refetch()} />
      ) : (
        <div className="card wait" aria-busy="true" />
      )}
    </section>
  );
}
