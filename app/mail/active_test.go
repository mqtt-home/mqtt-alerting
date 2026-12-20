package mail

import (
	"strconv"
	"testing"
	"time"
)

// The hot water cylinder is only charged between 09:30 and 17:00. Being cold
// outside of that says nothing; being cold five hours into it does.
const chargeRule = `[{
	"name": "hot-water-not-charged", "type": "state",
	"topics": ["home/vaillant/status"],
	"condition": {"field": "temp", "lt": 40},
	"active": ["09:30-17:00"],
	"for": "5h"
}]`

func at(hour, minute int) time.Time {
	return time.Date(2026, 12, 18, hour, minute, 0, 0, time.Local)
}

func cold(e *Engine, when time.Time) {
	e.HandleMessage("home/vaillant/status", []byte(`{"temp": 22}`), when)
}
func warm(e *Engine, when time.Time) {
	e.HandleMessage("home/vaillant/status", []byte(`{"temp": 48}`), when)
}
func firing(evs *[]Event) int {
	n := 0
	for _, ev := range *evs {
		if ev.Kind == EventFiring {
			n++
		}
	}
	return n
}

func TestActiveWindowIgnoresTheNight(t *testing.T) {
	e, got := newEngine(t, chargeRule)

	// cold since the evening bath: 17 hours until the next charge is normal
	cold(e, at(0, 0))
	for h := 1; h <= 9; h++ {
		e.Tick(at(h, 0))
	}
	if firing(got) != 0 {
		t.Fatalf("fired outside the window: %s", kinds(*got))
	}

	// the window opens at 09:30, the clock starts there and not at midnight
	e.Tick(at(9, 30))
	e.Tick(at(14, 29))
	if firing(got) != 0 {
		t.Fatalf("fired before 5h into the window: %s", kinds(*got))
	}
	e.Tick(at(14, 30))
	if firing(got) != 1 {
		t.Fatalf("did not fire 5h into the window: %s", kinds(*got))
	}
}

func TestActiveWindowChargedInTimeDoesNotFire(t *testing.T) {
	e, got := newEngine(t, chargeRule)
	cold(e, at(8, 0))
	e.Tick(at(9, 30))
	warm(e, at(12, 54))
	e.Tick(at(16, 0))
	if len(*got) != 0 {
		t.Fatalf("got %s", kinds(*got))
	}
}

func TestActiveWindowDropsWhatIsPendingWhenItCloses(t *testing.T) {
	e, got := newEngine(t, chargeRule)
	warm(e, at(11, 0))
	// drawn cold late in the window: three hours are not five
	cold(e, at(14, 0))
	e.Tick(at(16, 59))
	e.Tick(at(17, 0))
	e.Tick(at(20, 0))
	e.Tick(at(23, 0))
	if len(*got) != 0 {
		t.Fatalf("got %s", kinds(*got))
	}
}

func TestActiveWindowKeepsAFiredAlertUntilTheConditionClears(t *testing.T) {
	e, got := newEngine(t, chargeRule)
	cold(e, at(9, 30))
	e.Tick(at(14, 30))
	if firing(got) != 1 {
		t.Fatalf("did not fire: %s", kinds(*got))
	}
	// the window closes, the cylinder is still cold: no "resolved"
	e.Tick(at(17, 0))
	e.Tick(at(23, 0))
	if len(*got) != 1 {
		t.Fatalf("resolved by the clock: %s", kinds(*got))
	}
	warm(e, at(23, 30))
	if last := (*got)[len(*got)-1]; last.Kind != EventResolved {
		t.Fatalf("not resolved: %s", kinds(*got))
	}
}

func TestActiveWindowOverMidnight(t *testing.T) {
	w, err := parseWindow("22:00-06:00")
	if err != nil {
		t.Fatal(err)
	}
	for minute, want := range map[int]bool{22 * 60: true, 23*60 + 59: true, 0: true, 5*60 + 59: true, 6 * 60: false, 12 * 60: false, 21*60 + 59: false} {
		if w.contains(minute) != want {
			t.Errorf("minute %d: contains = %v, want %v", minute, !want, want)
		}
	}
}

func TestActiveIsValidated(t *testing.T) {
	for name, js := range map[string]string{
		"not a window":     `[{"name": "x", "type": "state", "topics": ["a"], "condition": {"equals": "1"}, "active": ["morning"]}]`,
		"bad time":         `[{"name": "x", "type": "state", "topics": ["a"], "condition": {"equals": "1"}, "active": ["25:00-26:00"]}]`,
		"empty window":     `[{"name": "x", "type": "state", "topics": ["a"], "condition": {"equals": "1"}, "active": ["09:00-09:00"]}]`,
		"not a state rule": `[{"name": "x", "type": "silence", "topics": ["a"], "for": "1m", "active": ["09:00-10:00"]}]`,
	} {
		if _, err := NewEngine(rules(t, js), t0); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// The windows come from the message, so changing the time programme on the
// heating moves the rule along.
const programmeRule = `[{
	"name": "hot-water-not-charged", "type": "state",
	"topics": ["home/vaillant/status"],
	"condition": {"field": "dhw.temp", "lt": 40},
	"active_field": "dhw.schedule",
	"active": ["00:00-00:01"],
	"for": "5h"
}]`

func week(window string) string {
	days := []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"}
	out := ""
	for i, d := range days {
		if i > 0 {
			out += ","
		}
		out += `"` + d + `": [` + window + `]`
	}
	return `{` + out + `, "max_slots_per_day": 3}`
}

func programme(e *Engine, when time.Time, temp int, schedule string) {
	e.HandleMessage("home/vaillant/status", []byte(`{"dhw": {"temp": `+itoa(temp)+`, "schedule": `+schedule+`}}`), when)
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestActiveFieldFollowsTheScheduleInTheMessage(t *testing.T) {
	e, got := newEngine(t, programmeRule)
	morning := week(`{"start": "09:30", "end": "17:00"}`)

	programme(e, at(0, 0), 22, morning)
	e.Tick(at(9, 0))
	e.Tick(at(9, 30))
	e.Tick(at(14, 29))
	if firing(got) != 0 {
		t.Fatalf("fired early: %s", kinds(*got))
	}

	// the programme is moved to the afternoon: the morning no longer counts
	afternoon := week(`{"start": "13:00", "end": "24:00"}`)
	programme(e, at(14, 29), 22, afternoon)
	e.Tick(at(14, 30))
	e.Tick(at(17, 59))
	if firing(got) != 0 {
		t.Fatalf("still on the old window: %s", kinds(*got))
	}
	e.Tick(at(19, 29))
	if firing(got) != 1 {
		t.Fatalf("did not fire 5h into the new window: %s", kinds(*got))
	}
}

func TestActiveFieldPerWeekday(t *testing.T) {
	e, got := newEngine(t, programmeRule)
	// 2026-12-18 is a Friday: only Saturday has a window
	onlySaturday := `{"friday": [], "saturday": [{"start": "09:30", "end": "17:00"}]}`
	programme(e, at(9, 30), 22, onlySaturday)
	e.Tick(at(16, 0))
	e.Tick(at(23, 0))
	if len(*got) != 0 {
		t.Fatalf("fired on a day without a window: %s", kinds(*got))
	}
	e.Tick(at(9, 30).AddDate(0, 0, 1))
	e.Tick(at(14, 30).AddDate(0, 0, 1))
	if firing(got) != 1 {
		t.Fatalf("did not fire on Saturday: %s", kinds(*got))
	}
}

func TestActiveFieldAcceptsAPlainListOfWindows(t *testing.T) {
	s, ok := scheduleFrom([]byte(`{"w": [{"start": "22:00", "end": "06:00"}]}`), "w")
	if !ok || !s.contains(at(23, 0)) || s.contains(at(12, 0)) {
		t.Fatalf("schedule %+v ok=%v", s, ok)
	}
}

// Without a readable schedule the configured windows apply (here: one minute
// at midnight, so effectively never).
func TestActiveFieldFallsBackToTheConfiguredWindows(t *testing.T) {
	e, got := newEngine(t, programmeRule)
	e.HandleMessage("home/vaillant/status", []byte(`{"dhw": {"temp": 22}}`), at(9, 30))
	e.Tick(at(16, 0))
	if len(*got) != 0 {
		t.Fatalf("got %s", kinds(*got))
	}
	for _, broken := range []string{`"soon"`, `{"monday": [{"start": "x", "end": "y"}]}`, `{"other": 1}`} {
		if _, ok := scheduleFrom([]byte(`{"s": `+broken+`}`), "s"); ok {
			t.Errorf("%s accepted as a schedule", broken)
		}
	}
}

// An open ventilation bypass is only wrong in the heating period.
const bypassRule = `[{
	"name": "bypass-open", "type": "state",
	"topics": ["wolf-cwl/status/bypass"],
	"condition": {"equals": "1"},
	"active_dates": ["11-01..02-29"],
	"for": "1h"
}]`

func on(month time.Month, day, hour int) time.Time {
	return time.Date(2026, month, day, hour, 0, 0, 0, time.Local)
}

func TestActiveDatesOnlyInTheHeatingPeriod(t *testing.T) {
	for _, tc := range []struct {
		name  string
		month time.Month
		day   int
		want  int
	}{
		{"summer", time.July, 15, 0},
		{"last day before", time.October, 31, 0},
		{"first day", time.November, 1, 1},
		{"over new year", time.January, 10, 1},
		{"last day", time.February, 28, 1},
		{"day after", time.March, 1, 0},
	} {
		e, got := newEngine(t, bypassRule)
		e.HandleMessage("wolf-cwl/status/bypass", []byte("1"), on(tc.month, tc.day, 8))
		e.Tick(on(tc.month, tc.day, 9))
		e.Tick(on(tc.month, tc.day, 10))
		if firing(got) != tc.want {
			t.Errorf("%s: fired %d times, want %d", tc.name, firing(got), tc.want)
		}
	}
}

func TestActiveDatesStartCountingWhenTheSeasonBegins(t *testing.T) {
	e, got := newEngine(t, bypassRule)
	e.HandleMessage("wolf-cwl/status/bypass", []byte("1"), on(time.October, 31, 20))
	e.Tick(on(time.October, 31, 23))
	if firing(got) != 0 {
		t.Fatalf("fired before the season: %s", kinds(*got))
	}
	e.Tick(on(time.November, 1, 0))
	e.Tick(on(time.November, 1, 1))
	if firing(got) != 1 {
		t.Fatalf("did not fire 1h into the season: %s", kinds(*got))
	}
}

func TestActiveDatesAreValidated(t *testing.T) {
	for _, bad := range []string{"11-01", "13-01..02-28", "11-01..02-30", "Nov..Feb"} {
		if _, err := NewEngine(rules(t, `[{"name":"x","type":"state","topics":["a"],"condition":{"equals":"1"},"active_dates":["`+bad+`"]}]`), t0); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// Cold when the charge window opens is every morning's normal state: the rule
// counts towards its deadline without being listed as a warning.
func TestQuietPendingIsNotListedUntilItFires(t *testing.T) {
	e, got := newEngine(t, `[{
		"name": "hot-water-not-charged", "type": "state",
		"topics": ["home/vaillant/status"],
		"condition": {"field": "temp", "lt": 40},
		"active": ["09:30-17:00"], "for": "5h", "quiet_pending": true
	}]`)
	cold(e, at(9, 0))
	e.Tick(at(9, 30))
	e.Tick(at(10, 0))
	st := e.GetStatus()
	if len(st.Alerts) != 0 || st.Rules[0].Pending != 0 || st.Rules[0].OK != 1 {
		t.Fatalf("listed while pending: alerts=%d pending=%d ok=%d", len(st.Alerts), st.Rules[0].Pending, st.Rules[0].OK)
	}
	e.Tick(at(14, 30))
	if firing(got) != 1 || len(e.GetStatus().Alerts) != 1 {
		t.Fatalf("did not fire at the deadline: %s", kinds(*got))
	}
}

func TestFieldWithDotsInTheKey(t *testing.T) {
	msg := []byte(`{"wlan1.Status": "Up", "wlan1": {"Status": "nested"}, "a.b": {"c.d": [{"e": 7}]}, "plain": {"x": 1}}`)
	for field, want := range map[string]string{
		"wlan1.Status": "Up", "a.b.c.d.0.e": "7", "plain.x": "1",
	} {
		if got, ok := extractValue(msg, field); !ok || got != want {
			t.Errorf("%s: got %q %v, want %q", field, got, ok, want)
		}
	}
	if _, ok := extractValue(msg, "wlan1.Missing"); ok {
		t.Error("found a field that is not there")
	}
}
