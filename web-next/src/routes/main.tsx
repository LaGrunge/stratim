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
import { createFileRoute } from '@tanstack/react-router';
import { q } from '../lib/api/client';
import { askedRepos, loadKept, loadScreen } from '../lib/routeData';
import { MainPage } from '../components/main/MainPage';
import narrow from '../components/main/MainPhone.css?url';

// The default branches and the crons with their last runs (Main v0).
export const Route = createFileRoute('/main')({
  loader: ({ context }) => loadScreen(narrow, loadKept(context.queryClient, q.heads(askedRepos()))),
  component: MainPage,
});
