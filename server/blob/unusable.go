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

package blob

import (
	"context"
	"io"
	"time"
)

// Unusable is a store that answers err to everything, for a server that
// goes on without one.
func Unusable(err error) Store { return unusable{err} }

type unusable struct{ err error }

func (u unusable) Put(context.Context, string, io.Reader, int64, PutOptions) (Written, error) {
	return Written{}, u.err
}

func (u unusable) Get(context.Context, string, Range) (io.ReadCloser, Info, error) {
	return nil, Info{}, u.err
}

func (u unusable) Stat(context.Context, string) (Info, error) { return Info{}, u.err }

func (u unusable) Delete(context.Context, string) error { return u.err }

func (u unusable) List(context.Context, string, string, int) (Page, error) { return Page{}, u.err }

func (u unusable) SignGet(context.Context, string, SignGetOptions) (SignedURL, error) {
	return SignedURL{}, u.err
}

func (u unusable) SignPut(context.Context, string, SignPutOptions) (SignedURL, error) {
	return SignedURL{}, u.err
}

func (u unusable) Sweep(context.Context, time.Duration) (int, error) { return 0, u.err }

// Free implements Free: there is no room in it.
func (u unusable) Free() (int64, error) { return 0, u.err }
