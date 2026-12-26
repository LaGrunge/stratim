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

/**
 * Who a login is of. A forge keeps the case of one, and takes any. The same
 * login on two forges may be of two people: they are one here as long as the
 * pull requests do not tell the forge of a login, and then nothing else is to
 * leave it out.
 */
export const personKey = (login: string, forgeId?: number) =>
  (forgeId === undefined ? '' : forgeId + ':') + login.toLowerCase();
