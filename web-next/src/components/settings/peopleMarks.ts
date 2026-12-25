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

// What the list of the sections tells of the users, organizations and repositories
// of the server.
import { useQuery } from '@tanstack/react-query';
import { orgsQ, reposQ, usersQ } from '../../lib/api/peopleList';
import { countMark, reposMark } from '../../lib/model/peopleMark';
import { ORGS, REPOS, USERS } from '../../lib/model/settings';

export function usePeopleMarks(enabled: boolean) {
  const users = useQuery({ ...usersQ(), enabled }).data;
  const orgs = useQuery({ ...orgsQ(), enabled }).data;
  const repos = useQuery({ ...reposQ(), enabled }).data;
  return {
    [USERS.key]: countMark(users?.items),
    [ORGS.key]: countMark(orgs?.items),
    [REPOS.key]: reposMark(repos?.items),
  };
}
