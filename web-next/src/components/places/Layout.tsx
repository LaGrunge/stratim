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

// Around the pages of settings: the list of places with the page beside it, from
// 960 px of window up. The page keeps its place in the tree when the window
// gets narrow or wide, with what is typed there.
import { Outlet } from '@tanstack/react-router';
import { useBeside } from '../../lib/room';
import { Places } from './Places';
import './Places.css';

export const Layout = () => (
  <div className="places">
    {useBeside() && <Places />}
    <div className="plc-p">
      <Outlet />
    </div>
  </div>
);
