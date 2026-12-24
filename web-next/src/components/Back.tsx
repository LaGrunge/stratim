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

import { useRouter } from '@tanstack/react-router';
import { Icon } from './glyphs';

/** Back, in the bar of a page on a phone: to where one came from; to `up` when it was opened by itself. */
export function Back({ label = 'Back', up }: { label?: string; up: () => void }) {
  const { history } = useRouter();
  return <BackButton label={label} onClick={() => (history.canGoBack() ? history.back() : up())} />;
}

export function BackButton({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button type="button" className="btn icon back" aria-label={label} onClick={onClick}>
      <Icon name="chev-r" size={18} />
    </button>
  );
}
