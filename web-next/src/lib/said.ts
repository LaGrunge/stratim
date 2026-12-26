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

// What an action tells on the page it leads to, once: that a repository was
// moved, or deleted, is told where its own page is not any more.
import { useEffect, useState } from 'react';

let said: { at: string; text: string } | undefined;
const heard = new Set<() => void>();

/** at: the name of the page that is to tell it, also when it is open already. */
export function sayAt(at: string, text: string) {
  said = { at, text };
  heard.forEach((hear) => hear());
}

export function useSaid(at: string): string {
  const [text, setText] = useState(() => (said?.at === at ? said.text : ''));
  useEffect(() => {
    const hear = () => {
      if (said?.at !== at) return;
      setText(said.text);
      said = undefined;
    };
    hear();
    heard.add(hear);
    return () => void heard.delete(hear);
  }, [at]);
  return text;
}
