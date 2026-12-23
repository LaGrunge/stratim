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
import { baseName, curlOf, fileUrl, plain } from '../../lib/model/outputs';
import { Icon } from '../glyphs';

/** A path, or a text with one: it may break after / _ - and a dot. Its letters go their way within it. */
export const Path = ({ children }: { children: string }) => (
  <bdi>
    {plain(children)
      .split(/(?<=[/_\-.])/)
      .map((x, i) => (
        <Fragment key={i}>
          {i > 0 && <wbr />}
          {x}
        </Fragment>
      ))}
  </bdi>
);

/** A button that copies a text; `of` names what it is of, where there are many. */
export function Copy({ text, label, of, icon }: { text: string; label: string; of?: string; icon?: boolean }) {
  const { copy, state } = useCopy();
  const s = state('c');
  const name = of ? `${label} of ${plain(of)}` : label;
  const said = s === 'copied' ? 'Copied' : s === 'failed' ? 'Could not copy' : '';
  return (
    <>
      <button
        type="button"
        className={'btn sm' + (icon ? ' icon quiet cp' : '') + (s === 'failed' ? ' bad' : '')}
        title={said || name}
        aria-label={name}
        onClick={() => void copy('c', text)}
      >
        <Icon name={s === 'copied' ? 'check' : s === 'failed' ? 'x' : 'copy'} size={15} />
        {!icon && <span>{said || label}</span>}
      </button>
      <span className="of-said" role="status">
        {said}
      </span>
    </>
  );
}

export const CopyCurl = ({ o, path, icon }: { o: Output; path: string; icon?: boolean }) => (
  <Copy text={curlOf(o, path, location.origin)} label="Copy curl" of={baseName(path)} icon={icon} />
);

/** A link to the file itself: the server sends it to keep, or asks to log in first. */
export function Download({ o, path, icon }: { o: Output; path: string; icon?: boolean }) {
  const name = plain(baseName(path));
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
