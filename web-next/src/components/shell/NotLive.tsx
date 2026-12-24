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

// The code that keeps the page current did not come, and asking for it again
// does not help, or not yet: over the page, which stays as it is.
import { useEffect, useState } from 'react';
import { Unread } from '../Unread';

export function NotLive({ error }: { error: unknown }) {
  const [closed, setClosed] = useState(false);
  const close = () => setClosed(true);
  useEffect(() => (closed ? undefined : whenBack(error, () => {}, close)), [error, closed]);
  if (closed) return null;
  return (
    <div className="over-page">
      <Unread
        title="What is on this page does not change by itself."
        error={error}
        button="Load the page again"
        onRetry={() => reopen(error, () => {})}
      >
        <button type="button" className="btn sm quiet" onClick={close}>
          Close
        </button>
      </Unread>
    </div>
  );
}
