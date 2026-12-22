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

import { useEffect, useLayoutEffect, useMemo, useRef, type RefObject } from 'react';
import { useQuery, type QueryKey, type UseQueryOptions } from '@tanstack/react-query';
import { useLive } from './live/useLive';
import { mark, markPainted } from './perf';
import { useKeepReport } from './routeData';

export interface Report<T> {
  data: T | undefined;
  readAt: number;
  error: Error | null;
  busy: boolean;
  /** it is of the filter before, while the one asked for is read */
  was: boolean;
  again: () => void;
  body: RefObject<HTMLDivElement | null>;
}

/** Reads a report, kept for the next opening, and marks when it is drawn; read makes the model, the same function each time. */
export function useReport<A, T, K extends QueryKey>(
  name: 'stats' | 'flakes',
  options: UseQueryOptions<A, Error, A, K>,
  read: (answer: A) => T,
): Report<T> {
  const { data, dataUpdatedAt, error, isPlaceholderData, isFetching, refetch } = useQuery(options);
  // what stands in for another query's answer is not kept as its own
  useKeepReport(options.queryKey, isPlaceholderData ? undefined : data, dataUpdatedAt);
  const model = useMemo(() => (data === undefined ? undefined : read(data)), [data, read]);
  const live = useLive();
  // for the counts of the rail; no event has a report read again
  useEffect(() => live.start(), [live]);
  const hasData = model !== undefined;
  useLayoutEffect(() => {
    if (!hasData) return;
    mark(`${name}:commit`);
    markPainted(`${name}:content`);
  }, [hasData, name]);
  // the button goes once the answer is in: the focus is on the page meanwhile
  const body = useRef<HTMLDivElement>(null);
  const again = () => {
    body.current?.focus();
    void refetch();
  };
  return { data: model, readAt: dataUpdatedAt, error, busy: isFetching, was: isPlaceholderData, again, body };
}
