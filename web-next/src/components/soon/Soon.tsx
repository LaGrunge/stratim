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

// The screens of later steps, each a calm page that says what it will show,
// and the page of an address that leads nowhere.
import { Link } from '@tanstack/react-router';
import { Icon, type IconName } from '../glyphs';
import './Soon.css';

export const SECTIONS = {
  actions: {
    title: 'Actions',
    icon: 'actions',
    when: 'U3',
    what: 'Your moves, in order: fix CI, answer every review comment, review, merge, and what waits on others.',
  },
  pulls: {
    title: 'Pull requests',
    icon: 'pr',
    when: 'U3',
    what: 'Open pull requests with their runs combined, who has the next move, and the state of their checks.',
  },
  main: {
    title: 'Main',
    icon: 'main',
    when: 'U3',
    what: 'The default branches and the crons: their last runs, and who owns a red one.',
  },
  flakes: {
    title: 'Flakes',
    icon: 'flakes',
    when: 'a later phase',
    what: 'Tests that pass and fail on the same code: how often, since when, and where they cluster.',
  },
  stats: {
    title: 'Stats',
    icon: 'stats',
    when: 'a later phase',
    what: 'Queue and run times, failure rates and their trends, per repository and per workflow.',
  },
  team: {
    title: 'Team',
    icon: 'team',
    when: 'a later phase',
    what: 'Who works on what: open pull requests, reviews waiting, and broken runs by owner.',
  },
  missing: {
    title: 'Nothing here',
    icon: 'search',
    when: '',
    what: 'This address leads to no page. The pipelines are a click away.',
  },
} satisfies Record<string, { title: string; icon: IconName; when: string; what: string }>;

export type SectionKey = keyof typeof SECTIONS;

export function Soon({ section }: { section: SectionKey }) {
  const s = SECTIONS[section];
  return (
    <div className="soon">
      <div className="soon-hd">
        <h1>{s.title}</h1>
      </div>
      <div className="soon-card">
        <span className="soon-ic">
          <Icon name={s.icon} size={20} />
        </span>
        <div className="soon-t">
          <p className="soon-w">{s.when ? `Coming in ${s.when === 'U3' ? 'step U3' : s.when}` : 'Not found'}</p>
          <p className="soon-d">{s.what}</p>
        </div>
        <Link to="/pipelines" className="btn sm mv">
          <Icon name="pipes" size={14} />
          Open Pipelines
        </Link>
      </div>
    </div>
  );
}
