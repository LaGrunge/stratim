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

import { useCallback, useEffect, useRef, useState, type InputHTMLAttributes, type RefObject } from 'react';
import { MAX_TEXT } from '../../lib/model/pipelines';
import { Icon } from '../glyphs';
import './filters.css';

/**
 * The text of a search that lives in the URL: what is typed shows at once,
 * and the URL follows it. wrote tells what was sent there; when the URL has
 * another by itself (back, a link, a filter cleared) it leads.
 */
export function useUrlText(value = '') {
  const [text, setText] = useState(value);
  const written = useRef(value);
  useEffect(() => {
    if (value === written.current) return;
    written.current = value;
    setText(value);
  }, [value]);
  const wrote = useCallback((q = '') => void (written.current = q), []);
  return { text, setText, wrote };
}

/** The search of a filter bar. */
export function Find({
  text,
  label,
  placeholder = label,
  inputRef,
  onText,
  onEscape,
  combo,
}: {
  text: string;
  label: string;
  placeholder?: string;
  inputRef: RefObject<HTMLInputElement | null>;
  onText: (text: string) => void;
  onEscape: (input: HTMLInputElement) => void;
  /** of one that offers something for the text: its role and the list */
  combo?: InputHTMLAttributes<HTMLInputElement>;
}) {
  return (
    <label className="find">
      <Icon name="search" size={15} />
      <input
        ref={inputRef}
        value={text}
        maxLength={MAX_TEXT}
        placeholder={placeholder}
        aria-label={label}
        {...combo}
        spellCheck={false}
        onChange={(e) => onText(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== 'Escape') return;
          e.preventDefault();
          onEscape(e.currentTarget);
        }}
      />
    </label>
  );
}
