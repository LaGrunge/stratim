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

// The page is to be left with something in its form that is lost then.
import { useEffect, useRef, type ReactNode } from 'react';
import { useSecondClick } from '../../lib/secondClick';

export function Leaving({
  title,
  onStay,
  onLeave,
  children,
}: {
  title: string;
  onStay: () => void;
  onLeave: () => void;
  /** what is lost */
  children: ReactNode;
}) {
  const stay = useRef<HTMLButtonElement>(null);
  useSecondClick();
  useEffect(() => stay.current?.focus(), []);
  return (
    <div
      className="top"
      role="group"
      aria-label={title}
      data-testid="leaving"
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.preventDefault();
        onStay();
      }}
    >
      <div>
        <b>{title}</b> {children}
      </div>
      <div className="acts">
        <button type="button" className="btn" ref={stay} onClick={onStay}>
          Stay
        </button>
        <button type="button" className="btn bad" onClick={onLeave}>
          Leave
        </button>
      </div>
    </div>
  );
}
