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

package model

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHistogramSmallExact(t *testing.T) {
	for seconds := range int64(51) {
		h := Histogram{}
		h.Observe(seconds)
		got, ok := h.Quantile(0.5)
		assert.True(t, ok)
		assert.Equal(t, seconds, got)
	}
	_, ok := Histogram{}.Quantile(0.5)
	assert.False(t, ok, "none of nothing")
}

// The histograms of days added are that of all, within 1 % of the values.
func TestHistogramDaysAdd(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	var values []int64
	total := Histogram{}
	for range 28 {
		day := Histogram{}
		for range random.IntN(40) {
			v := random.Int64N(20000)
			values = append(values, v)
			day.Observe(v)
		}
		total.AddEncoded(day.Encode())
	}
	slices.Sort(values)
	assert.Equal(t, int64(len(values)), total.Count())
	for _, q := range []float64{0, 0.1, 0.5, 0.9, 1} {
		exact := values[max(int(math.Ceil(q*float64(len(values)))), 1)-1]
		got, ok := total.Quantile(q)
		assert.True(t, ok)
		assert.InDelta(t, exact, got, float64(exact)*0.01+1, "quantile %g", q)
	}
}

func TestHistogramEncodedCutShort(t *testing.T) {
	h := Histogram{}
	for _, seconds := range []int64{2, 1000000, 1000000} {
		h.Observe(seconds)
	}
	data := h.Encode()
	back := Histogram{}
	back.AddEncoded(data)
	assert.Equal(t, h, back)
	for n := range data {
		assert.NotPanics(t, func() { new(Histogram).AddEncoded(data[:n]) })
	}
}

func TestStatsDayOf(t *testing.T) {
	assert.Equal(t, int64(DaySeconds), StatsDayOf(DaySeconds))
	assert.Equal(t, int64(DaySeconds), StatsDayOf(2*DaySeconds-1))
	assert.Equal(t, int64(2*DaySeconds), StatsDayOf(2*DaySeconds))
}

// Whole seconds a bucket does not tell apart are a second off at most.
func TestHistogramSeconds(t *testing.T) {
	for seconds := int64(0); seconds <= 100; seconds++ {
		h := Histogram{}
		h.Observe(seconds)
		told, ok := h.Quantile(0.5)
		assert.True(t, ok)
		assert.InDelta(t, seconds, told, 1)
		if seconds <= 50 {
			assert.Equal(t, seconds, told)
		}
	}
}
