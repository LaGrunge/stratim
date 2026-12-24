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

// Loads Files.tsx and what it looks like in a narrow window, once the files
// are asked for.
import { narrowCss } from '../../lib/layout';
import { lazyPart } from '../lazyPart';
import narrow from './FilesPhone.css?url';

const load = async () => {
  const [files] = await Promise.all([import('./Files'), narrowCss(narrow)]);
  return files;
};

const UNREAD = 'The files could not be shown.';
export const FilesTab = lazyPart(UNREAD, async () => ({ default: (await load()).FilesTab }));
export const AllFiles = lazyPart(UNREAD, async () => ({ default: (await load()).AllFiles }), <p className="of-page" />);
