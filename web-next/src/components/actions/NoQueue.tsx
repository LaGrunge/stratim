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

// What Actions shows instead of a queue when there is none of the name in its address.
import { Link } from '@tanstack/react-router';

/** There is no queue of that name to show: it is a bot, nobody's, or not known whether it is somebody's. */
export default function NoQueue({
  is,
  login,
  where,
  failed,
  onRetry,
}: {
  is: 'bot' | 'nobody' | 'unsure';
  login: string;
  where: string;
  /** what was asked for could not be read */
  failed: boolean;
  onRetry: () => void;
}) {
  return (
    <div className="act-empty" data-testid="no-queue">
      {is === 'bot' ? (
        <span>
          <b>{login} is a bot.</b> Its pull requests wait for people.{' '}
          <Link to="/pulls" search={{ author: login }} className="lnk">
            See them
          </Link>
        </span>
      ) : is === 'nobody' ? (
        <span>
          <b>
            Nobody {where} is called {login}.
          </b>
        </span>
      ) : (
        <span>
          <b>
            What waits for {login} is not known{failed ? '' : ' yet'}.
          </b>{' '}
          Not all people and pull requests {where} {failed ? 'could be' : 'are'} read.
        </span>
      )}
      {is === 'unsure' && failed && (
        <button type="button" className="btn sm" onClick={onRetry}>
          Retry
        </button>
      )}
      <Link to="/" className="btn sm">
        Back to yours
      </Link>
    </div>
  );
}
