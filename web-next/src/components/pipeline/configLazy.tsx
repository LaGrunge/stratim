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

// The config of a pipeline is loaded when it is opened.
import { useEffect, useState } from 'react';
import { WAIT_MS } from '../../lib/layout';
import { lazyPart } from '../lazyPart';

/** What is told of the wait, once it is one. */
export function Reading() {
  const [late, setLate] = useState(false);
  useEffect(() => {
    const t = setTimeout(() => setLate(true), WAIT_MS);
    return () => clearTimeout(t);
  }, []);
  return (
    <p className="log-none" role="status">
      {late && 'Reading the config…'}
    </p>
  );
}

export const Config = lazyPart('The config could not be shown.', () => import('./Config'), <Reading />);
