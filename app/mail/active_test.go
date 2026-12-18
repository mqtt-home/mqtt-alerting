package mail

import (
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
