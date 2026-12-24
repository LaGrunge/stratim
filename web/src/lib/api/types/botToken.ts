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

// the scopes and statuses are open: a newer server may tell others
export type BotScope = 'read' | 'restart' | 'settings' | (string & {});

export type BotTokenStatus = 'active' | 'expired' | 'revoked' | (string & {});

// A bot token as the API shows it: never its secret.
export interface BotToken {
  id: number;
  owner_id: number;
  name: string;
  // the start of the token, to tell it
  prefix: string;
  scopes: BotScope[];
  // the repos it is restricted to; none is all those of its owner
  repo_ids: number[];
  // RFC 3339; last_used_at and revoked_at are left out until it is so
  created_at: string;
  expires_at: string;
  last_used_at?: string;
  revoked_at?: string;
  status: BotTokenStatus;
}

// A page of bot tokens, newest first; next_cursor asks for the next one.
export interface BotTokenPage {
  items: BotToken[];
  next_cursor?: string;
}

// A bot token just created, with its secret: the only time it is told.
export interface BotTokenCreated extends BotToken {
  token: string;
}

export interface BotTokenRequest {
  name: string;
  scopes: BotScope[];
  repo_ids: number[];
  expires_in_days: number;
}
