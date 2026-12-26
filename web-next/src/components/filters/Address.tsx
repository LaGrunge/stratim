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

import type { ReactNode } from 'react';
import { useRouterState } from '@tanstack/react-router';
import { Icon } from '../glyphs';

/**
 * The address of a list as it stands, to show that its filters live in it. It
 * alone is drawn again for a new address: the list is once its filters are read.
 */
export function Address({ children }: { children?: ReactNode }) {
  const href = useRouterState({ select: (s) => s.location.pathname + s.location.searchStr });
  return (
    <span className="fb-url" title={href}>
      <Icon name="filter" size={14} />
      <span className="u">{href}</span>
      {children}
    </span>
  );
}
