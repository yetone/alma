package quotas

import (
	"context"
	"errors"
	"testing"
	"time"
)

const kiroUsage = "\x1b[1mEstimated Usage\x1b[0m | resets on 2027-01-01 | KIRO PRO\r\n" +
	"Bonus credits\r\n" +
	"Kiro holiday credits: 8000.00/10000 credits used, expires in 33 days\r\n" +
	"Trial credits: 500/500 credits used, expires in 1 day\r\n" +
	"Credits (315.00 of 315 covered in plan), 100.0%\r\n"

func TestKiroReadsThePlanAndEachBonusPool(t *testing.T) {
	src := Kiro(func(context.Context) (string, error) { return kiroUsage, nil })
	got, ok := src.Read(context.Background(), false)
	if !ok || len(got) != 1 {
		t.Fatalf("ok %v, %+v", ok, got)
	}
	resets := time.Date(2027, 1, 1, 0, 0, 0, 0, time.Local).UTC().Format(time.RFC3339)
	want := []Window{
		{Name: "Monthly", Used: 100, ResetsAt: resets},
		{Name: "Expires 33d", Group: "Kiro holiday credits", Used: 80},
		{Name: "Expires 1d", Group: "Trial credits", Used: 100},
	}
	a := got[0]
	if a.Provider != "kiro" || a.Plan != "PRO" || len(a.Windows) != len(want) {
		t.Fatalf("%+v", a)
	}
	for i, w := range want {
		if a.Windows[i] != w {
			t.Errorf("window %d: %+v, want %+v", i, a.Windows[i], w)
		}
	}
}

func TestKiroWithoutAnAnswer(t *testing.T) {
	for _, c := range []struct {
		name, out string
		err       error
		ok        bool
	}{
		{name: "not installed", ok: true},
		{name: "signed out", out: "You are not logged in"},
		{name: "failed", err: errors.New("timeout")},
	} {
		src := Kiro(func(context.Context) (string, error) { return c.out, c.err })
		if got, ok := src.Read(context.Background(), false); ok != c.ok || len(got) != 0 {
			t.Errorf("%s: ok %v, %+v", c.name, ok, got)
		}
	}
}
