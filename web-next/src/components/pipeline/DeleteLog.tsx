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

// The question before the log of a step is deleted, under the tabs of its panel: what goes, and what stays.
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { forgetLog, HttpError, post, postHeaders, withCsrf } from '../../lib/api/client';
import { logQ } from '../../lib/api/logs';
import type { Step } from '../../lib/api/types';
import { num } from '../../lib/model/words';
import { useSecondClick } from '../../lib/secondClick';
import './DeleteLog.css';

/** Why a log was not deleted. */
function whyNot(e: unknown): string {
  if (!(e instanceof HttpError)) return 'Could not reach the server. Check the connection and try again.';
  switch (e.status) {
    case 401:
      return 'Sign in to delete the log.';
    case 403:
      return 'Only an admin of the repository deletes a log.';
    case 404:
      return 'The step is gone.';
    case 409:
      // it runs, or its tests are not read yet
      return `${e.message.charAt(0).toUpperCase()}${e.message.slice(1)}.`;
  }
  return `Could not delete all of it: ${e.message || 'HTTP ' + e.status}. Try again.`;
}

export default function DeleteLog({ step, number, onClose }: { step: Step; number: number; onClose: () => void }) {
  const qc = useQueryClient();
  const log = useQuery(logQ.meta(step.id)).data;
  const [state, setState] = useState<'asked' | 'sent' | { failed: string }>('asked');
  const keep = useRef<HTMLButtonElement>(null);
  const box = useRef<HTMLDivElement>(null);
  const gone = useRef(false);
  useSecondClick();
  // the focus goes back to the menu, and to the tab once the log and its menu are gone
  useLayoutEffect(() => {
    const from = document.activeElement;
    const asked = box.current!;
    const panel = asked.closest('.panel');
    return () => {
      const at = document.activeElement;
      if (at && at !== document.body && !asked.contains(at)) return;
      const to = !gone.current && from !== document.body ? from : panel?.querySelector('[aria-selected=true]');
      (to as HTMLElement | null | undefined)?.focus();
    };
  }, []);
  const sent = state === 'sent';
  useEffect(() => {
    if (!sent) keep.current?.focus();
  }, [sent]);
  const lines = log?.line_count;
  const size = [
    lines && `${num(lines)} line${lines === 1 ? '' : 's'}`,
    step.attempts && step.attempts > 1 && `${step.attempts} attempts`,
  ].filter(Boolean);

  const send = async () => {
    setState('sent');
    try {
      await withCsrf(qc, (csrf) =>
        post<void>(`api/v2/steps/${step.id}/log`, {}, postHeaders(csrf), undefined, 'DELETE'),
      );
    } catch (e) {
      setState({ failed: whyNot(e) });
      return;
    }
    gone.current = true;
    await forgetLog(qc, step.id);
    onClose();
  };

  return (
    <div
      className="del-log"
      ref={box}
      role="group"
      aria-labelledby="del-log"
      onKeyDown={(e) => {
        if (e.key !== 'Escape' || sent) return;
        // else it closes the step
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }}
      data-testid="delete-log"
    >
      <div>
        <p id="del-log">
          Delete the log of {step.name} in #{number}? {size.length > 0 && size.join(', ') + '. '}The cause, the test
          results and the files it kept stay: if a secret leaked, it may be there too. This cannot be undone.
        </p>
        {typeof state === 'object' && (
          <p className="bad" role="alert">
            {state.failed}
          </p>
        )}
      </div>
      <button type="button" className="btn" ref={keep} disabled={sent} onClick={onClose}>
        Keep
      </button>
      <button type="button" className="btn danger" disabled={sent} onClick={() => void send()} data-testid="delete-yes">
        {sent ? 'Deleting…' : 'Delete'}
      </button>
    </div>
  );
}
