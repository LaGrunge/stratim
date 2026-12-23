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
// What the files of steps are shown with: their paths, and the buttons that
// get them.
import { Fragment } from 'react';
import type { Output } from '../../lib/api/types';
import { useCopy } from '../../lib/clipboard';
import { baseName, curlOf, fileUrl } from '../../lib/model/outputs';
import { Icon } from '../glyphs';

/** A path, or a text with one: it may break after / _ - and a dot. */
export function Path({ children }: { children: string }) {
  return children.split(/(?<=[/_\-.])/).map((x, i) => (
    <Fragment key={i}>
      {i > 0 && <wbr />}
      {x}
    </Fragment>
  ));
}

export function Copy({ text, label, icon }: { text: string; label: string; icon?: boolean }) {
  const { copy, state } = useCopy();
  const s = state('c');
  return (
    <button
      type="button"
      className={'btn sm' + (icon ? ' icon quiet cp' : '')}
      title={label}
      aria-label={label}
      onClick={() => void copy('c', text)}
    >
      <Icon name={s === 'copied' ? 'check' : 'copy'} size={15} />
      {!icon && <span>{s === 'copied' ? 'Copied' : s === 'failed' ? 'Could not copy' : label}</span>}
    </button>
  );
}

export const CopyCurl = ({ o, path, icon }: { o: Output; path: string; icon?: boolean }) => (
  <Copy text={curlOf(o, path, location.origin)} label="Copy curl" icon={icon} />
);

/** A link to the file itself: the server sends it to keep, or asks to log in first. */
export function Download({ o, path, icon }: { o: Output; path: string; icon?: boolean }) {
  const name = baseName(path);
  return (
    <a
      className={'btn sm' + (icon ? ' icon quiet' : ' mv')}
      href={fileUrl(o, path)}
      title={`Download ${name}`}
      aria-label={`Download ${name}`}
    >
      <Icon name="down" size={15} />
      {!icon && <span>Download</span>}
    </a>
  );
}
