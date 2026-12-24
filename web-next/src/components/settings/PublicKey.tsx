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

// The key the extensions check with that a request is of this server.
import { useQuery } from '@tanstack/react-query';
import { settingsQ } from '../../lib/api/settings';
import { useCopy } from '../../lib/clipboard';
import { Unread } from '../Unread';

export function PublicKey() {
  const { data: key, error, isFetching, refetch } = useQuery(settingsQ.publicKey());
  const { copy, state } = useCopy();
  const is = state('key');
  return (
    <div className="card key" data-testid="public-key">
      <div className="op">
        <div>
          <h3>Public key of the signatures</h3>
          <p>Every request to these services is signed. With this key they check that it comes from this server.</p>
        </div>
        {key && (
          <button type="button" className="btn" onClick={() => void copy('key', key)}>
            {is === 'copied' ? 'Copied' : is === 'failed' ? 'Not copied' : 'Copy'}
          </button>
        )}
      </div>
      {key ? (
        <pre>{key.trim()}</pre>
      ) : (
        error &&
        !isFetching && <Unread title="The key could not be read." error={error} onRetry={() => void refetch()} />
      )}
    </div>
  );
}
