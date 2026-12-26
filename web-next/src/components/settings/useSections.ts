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

// The sections of a place with what each tells of itself, for the list of places
// and for the frame of a narrow window: the same reads as in the sections.
import { useEffect } from 'react';
import { useQuery } from '@tanstack/react-query';
import { q } from '../../lib/api/client';
import { forgesQ } from '../../lib/api/forgeList';
import { queueQ } from '../../lib/api/queueRead';
import { repositoryQ } from '../../lib/api/repository';
import { settingsQ } from '../../lib/api/settings';
import { tokensQ } from '../../lib/api/tokenList';
import { agentsMark } from '../../lib/model/agentsMark';
import { countMark } from '../../lib/model/peopleMark';
import { queueMark } from '../../lib/model/queueMark';
import { repositoryMark } from '../../lib/model/repositoryMark';
import {
  AGENTS,
  brokenCrons,
  CRONS,
  FORGES,
  PULLS_KEYS,
  QUEUE,
  REPOSITORY,
  SECTIONS,
  setHere,
  TOKENS,
  type Level,
  type Mark,
  type Section,
} from '../../lib/model/settings';
import { tokensMark } from '../../lib/model/tokensMark';
import { tellHidden } from '../../lib/settingsPlace';
import { useAgents, useLevel, useRegistries, useSecrets } from './level';
import { usePeopleMarks } from './peopleMarks';

export interface Shown extends Section {
  mark?: Mark;
  /** whether the reader has it; not told until it is known */
  has?: boolean;
}

/** The class of what a section tells of itself. */
export const ownClass = ({ bad, warn, plain }: Mark) => 'own' + (bad ? ' bad' : warn ? ' warn' : plain ? ' n' : '');

/** name: of the repository or of the organization. Those of the server are for its admins to ask for. */
export function useSections(level: Level, name: string): Shown[] {
  const ofSets = level === 'repo' || level === 'org';
  const { settings } = useLevel(level === 'org' ? 'org' : 'repo', name, ofSets);
  const agents = useAgents(level, name);
  const schema = useQuery({ ...settingsQ.schema(), enabled: !!settings }).data;
  const lists = { secrets: useSecrets(level, name), registries: useRegistries(level, name) };
  const heads = useQuery({ ...q.heads([name]), enabled: level === 'repo' }).data;
  const stands = useQuery({ ...repositoryQ(name), enabled: level === 'repo' }).data;
  const tokens = useQuery({ ...tokensQ(), enabled: level === 'you' }).data;
  const server = level === 'server';
  const queue = useQuery({ ...queueQ(), enabled: server }).data;
  const forges = useQuery({ ...forgesQ(), enabled: server }).data;
  const people = usePeopleMarks(server);

  const marks: Record<string, Mark | undefined> = {
    ...people,
    [CRONS.key]: brokenCrons(heads?.items),
    [REPOSITORY.key]: repositoryMark(stands),
    [TOKENS.key]: tokensMark(tokens, Date.now()),
    [QUEUE.key]: queueMark(queue),
    [FORGES.key]: countMark(forges?.items),
    [AGENTS.key]: agentsMark(agents.read.data?.items),
  };
  const has = ({ key, needs, held }: Section): boolean | undefined => {
    if (needs) return settings ? needs in settings.settings : undefined;
    if (held) return lists[held].refused ? false : !!lists[held].place || undefined;
    if (key !== AGENTS.key) return true;
    if (agents.refused || agents.may === false) return false;
    return (agents.may && !!agents.place) || undefined;
  };
  const sections = SECTIONS[level].map((s, i) => ({
    ...s,
    has: has(s),
    mark:
      marks[s.key] ??
      (s.held && countMark(lists[s.held].read.data?.items)) ??
      setHere(settings, i ? schema?.settings?.flatMap((f) => (f.section === s.key && f.key ? f.key : [])) : PULLS_KEYS),
  }));
  const hidden = sections.filter((s) => s.has === false).map((s) => s.key);
  useEffect(() => tellHidden({ level, name }, hidden), [level, name, hidden.join()]);
  return sections;
}
