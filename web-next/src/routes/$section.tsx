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

import { createFileRoute, notFound } from '@tanstack/react-router';
import { SECTIONS, Soon, type SectionKey } from '../components/soon/Soon';

// The screens of later steps: a calm page each, not a broken link.
export const Route = createFileRoute('/$section')({
  beforeLoad: ({ params }) => {
    if (!(params.section in SECTIONS) || params.section === 'missing') throw notFound();
  },
  component: function SectionPage() {
    const { section } = Route.useParams();
    return <Soon section={section as SectionKey} />;
  },
});
