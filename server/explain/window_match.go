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

package explain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"regexp/syntax"
	"unicode/utf8"
)

const (
	// How many instructions a regular expression may have: each
	// may be looked at for every character of a line. One without repetitions
	// like {0,1000}, which are written out, has about as many as characters.
	maxRegexSize = 1000
	// How many times an instruction may be looked at in one go,
	// with no look at the time: some tens of milliseconds.
	matchAtOnce = 4 << 20
	// The characters matched between two looks at the time.
	matchRunes = 1 << 10
)

// CompileRegex compiles a regular expression a window is filtered by.
func CompileRegex(expr string, ignoreCase bool) (*regexp.Regexp, error) {
	if len(expr) > MaxGrepBytes {
		return nil, fmt.Errorf("at most %d bytes", MaxGrepBytes)
	}
	if ignoreCase {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return nil, err
	}
	if regexSize(re) > maxRegexSize {
		return nil, errors.New("too large with its repetitions written out: make the numbers in {} smaller, or use * or +")
	}
	return re, nil
}

// Matcher tells of texts whether they match the grep or regex of the query, nil
// if it has none. Once ctx is done it ends, also within a text, and what it told
// of that one does not count.
func (q WindowQuery) Matcher(ctx context.Context) func([]byte) bool {
	switch {
	case q.Regex != nil:
		return regexMatcher(ctx, q.Regex)
	case q.Grep == "":
		return nil
	case !q.IgnoreCase:
		grep := []byte(q.Grep)
		return func(text []byte) bool { return bytes.Contains(text, grep) }
	}
	grep := appendLower(nil, []byte(q.Grep))
	var lower []byte
	return func(text []byte) bool {
		lower = appendLower(lower[:0], text)
		return bytes.Contains(lower, grep)
	}
}

// regexSize is how many instructions the expression has.
func regexSize(re *regexp.Regexp) int {
	parsed, err := syntax.Parse(re.String(), syntax.Perl)
	if err != nil {
		return 0 // it was compiled
	}
	prog, err := syntax.Compile(parsed.Simplify())
	if err != nil {
		return 0
	}
	return len(prog.Inst)
}

// regexMatcher is Matcher of an expression.
func regexMatcher(ctx context.Context, re *regexp.Regexp) func([]byte) bool {
	short := matchAtOnce / max(regexSize(re), 1)
	runes := &runeReader{ctx: ctx}
	return func(text []byte) bool {
		if len(text) <= short {
			return re.Match(text)
		}
		runes.text, runes.left = text, matchRunes
		return re.MatchReader(runes)
	}
}

// runeReader gives the characters of a text until ctx is done.
type runeReader struct {
	ctx  context.Context //nolint:containedctx // of the one read it is for
	text []byte
	left int // until the next look at ctx
}

// ReadRune implements io.RuneReader.
func (r *runeReader) ReadRune() (rune, int, error) {
	if len(r.text) == 0 {
		return 0, 0, io.EOF
	}
	if r.left--; r.left < 0 {
		if err := r.ctx.Err(); err != nil {
			return 0, 0, err
		}
		r.left = matchRunes
	}
	c, size := rune(r.text[0]), 1
	if c >= utf8.RuneSelf {
		c, size = utf8.DecodeRune(r.text)
	}
	r.text = r.text[size:]
	return c, size, nil
}
