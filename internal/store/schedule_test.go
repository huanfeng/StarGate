package store

import (
	"testing"
	"time"
)

func TestScheduleNext(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, loc) // Wednesday
	d := Schedule{Enabled: true, Kind: "daily", At: "04:30"}
	if n := d.Next(time.Time{}, now); !n.Equal(time.Date(2026, 12, 17, 4, 30, 0, 0, loc)) {
		t.Fatal(n)
	}
	if n := d.Next(time.Date(2026, 12, 15, 4, 30, 0, 0, loc), now); !n.Equal(time.Date(2026, 12, 16, 4, 30, 0, 0, loc)) {
		t.Fatal(n) // missed slot today -> due now
	}
	w := Schedule{Enabled: true, Kind: "weekly", At: "03:00", Weekday: 0}
	if n := w.Next(time.Time{}, now); !n.Equal(time.Date(2026, 12, 20, 3, 0, 0, 0, loc)) {
		t.Fatal(n)
	}
	i := Schedule{Enabled: true, Kind: "interval", Hours: 6}
	if n := i.Next(now, now); !n.Equal(now.Add(6 * time.Hour)) {
		t.Fatal(n)
	}
	if n := (Schedule{Kind: "daily", At: "04:00"}).Next(time.Time{}, now); !n.IsZero() {
		t.Fatal("disabled must be zero")
	}
}

func TestMigrate(t *testing.T) {
	d := &Data{Settings: Defaults()}
	d.Settings.MixedPort, d.Settings.MixedListen, d.Settings.SubRefreshHours = 7890, "0.0.0.0", 12
	d.Migrate()
	if len(d.Inbounds) != 1 || d.Inbounds[0].Port != 7890 || d.Settings.MixedPort != 0 {
		t.Fatalf("%+v", d.Inbounds)
	}
	if s := d.Schedules[TaskSubs]; s == nil || s.Hours != 12 || d.Settings.SubRefreshHours != 0 {
		t.Fatalf("%+v", s)
	}
}
