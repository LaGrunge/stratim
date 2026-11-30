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

package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchedule(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	require.NoError(t, err)
	s, err := ParseSchedule("Mon-Fri 08:00-20:00", berlin)
	require.NoError(t, err)

	at := func(day, hh, mm int) time.Time {
		// 2026-11-30 is a Monday
		return time.Date(2026, 11, 30+day, hh, mm, 0, 0, berlin)
	}
	assert.True(t, s.Holds(at(0, 8, 0)), "from the start")
	assert.False(t, s.Holds(at(0, 7, 59)))
	assert.True(t, s.Holds(at(4, 19, 59)), "Friday")
	assert.False(t, s.Holds(at(4, 20, 0)), "the end not included")
	assert.False(t, s.Holds(at(5, 12, 0)), "Saturday")
	assert.True(t, s.Holds(time.Date(2026, 11, 30, 7, 30, 0, 0, time.UTC)), "told in its own zone: 08:30 in Berlin")
	assert.Equal(t, "Mon-Fri 08:00-20:00 Europe/Berlin", s.String())

	var always *Schedule
	assert.True(t, always.Holds(at(6, 3, 0)))
	assert.Equal(t, "always", always.String())
}

func TestScheduleDays(t *testing.T) {
	s, err := ParseSchedule("sat,Sun 10:00-12:00", time.UTC)
	require.NoError(t, err)
	assert.True(t, s.Holds(time.Date(2026, 12, 5, 11, 0, 0, 0, time.UTC)), "Saturday")
	assert.False(t, s.Holds(time.Date(2026, 12, 4, 11, 0, 0, 0, time.UTC)), "Friday")

	wraps, err := ParseSchedule("Fri-Mon 00:00-23:59", time.UTC)
	require.NoError(t, err)
	assert.True(t, wraps.Holds(time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)), "Sunday, in a range over the week's end")
	assert.False(t, wraps.Holds(time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)), "Wednesday")
}

func TestScheduleRefused(t *testing.T) {
	for _, text := range []string{"", "Mon-Fri", "Funday 08:00-20:00", "Mon-Fri 8-20", "Mon-Fri 20:00-08:00", "Mon-Xyz 08:00-09:00"} {
		_, err := ParseSchedule(text, time.UTC)
		assert.Error(t, err, text)
	}
}
