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

// The page of an address that leads nowhere.
import type { ReactNode } from 'react';
import { Link } from '@tanstack/react-router';
import { Icon } from '../glyphs';
import { ScreenTitle } from '../Sign';
import './NotFound.css';

/** children: what is not there, when that is known. */
export function NotFound({ children }: { children?: ReactNode }) {
  return (
    <div className="lost">
      <div className="phd">
        <ScreenTitle icon="search">Nothing here</ScreenTitle>
      </div>
      <div className="lost-card">
        <span className="lost-ic">
          <Icon name="search" size={20} />
        </span>
        <div className="lost-t">
          <p className="lost-w">Not found</p>
          <p className="lost-d">{children ?? 'This address leads to no page. The pipelines are a click away.'}</p>
        </div>
        <Link to="/pipelines" className="btn sm mv">
          <Icon name="pipes" size={14} />
          Open Pipelines
        </Link>
      </div>
    </div>
  );
}
