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

// Has the server read from the forge anew which repositories the user may see.
import { useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { readAgain, whyNot } from '../../lib/api/changeRepo';
import { Why } from '../SignedOut';

export function ReadAgain({ forge }: { forge?: string }) {
  const qc = useQueryClient();
  const [is, setIs] = useState<'busy' | 'done' | { why: string }>();
  const busy = useRef(false);
  const read = async () => {
    if (busy.current) return;
    busy.current = true;
    setIs('busy');
    try {
      await readAgain(qc);
      setIs('done');
    } catch (e) {
      setIs({ why: whyNot(e) });
    }
    busy.current = false;
  };
  return (
    <div className="again">
      <span role="status">{is === 'done' && 'Read just now.'}</span>
      <button type="button" className="btn sm" aria-disabled={is === 'busy'} onClick={() => void read()}>
        {is === 'busy' ? 'Reading…' : `Read again${forge ? ` from ${forge}` : ''}`}
      </button>
      {typeof is === 'object' && (
        <p className="er" role="alert">
          They could not be read again. <Why text={is.why} />
        </p>
      )}
    </div>
  );
}
