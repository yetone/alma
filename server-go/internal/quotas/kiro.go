package quotas

// Kiro's login, as its CLI tells it.

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// kiroEvery: the CLI takes seconds to answer and nothing here tells when the
// credits were used, so it is asked on the clock.
const kiroEvery = 5 * time.Minute

var (
	kiroANSI  = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)
	kiroHead  = regexp.MustCompile(`Estimated Usage \| resets on (\d{4}-\d{2}-\d{2}) \| (.+)`)
	kiroPlan  = regexp.MustCompile(`(?m)^Credits \(([\d.]+) of ([\d.]+) covered in plan\)`)
	kiroBonus = regexp.MustCompile(`(?m)^(.+?): ([\d.]+)/([\d.]+) credits used, expires in (\d+) days?`)
)

// Kiro reads the credits of the Kiro CLI's login through usage, which gives
// the text of /usage, "" where there is no Kiro CLI.
func Kiro(usage func(ctx context.Context) (string, error)) Source {
	return Source{Name: "kiro", Every: kiroEvery, Read: func(ctx context.Context, _ bool) ([]Account, bool) {
		out, err := usage(ctx)
		if err != nil {
			return nil, false
		}
		if out == "" {
			return nil, true
		}
		a, ok := kiroAccount(out)
		if !ok {
			return nil, false // signed out, or words we don't know
		}
		return []Account{a}, true
	}}
}

// kiroAccount reads the plan's monthly credits and each pool of bonus
// credits. A pool is a group of its own, so the app's figure for the account
// is the pool with the most left: a spent month is not a spent account while
// bonus credits remain.
func kiroAccount(out string) (Account, bool) {
	out = strings.ReplaceAll(kiroANSI.ReplaceAllString(out, ""), "\r", "")
	a := Account{Provider: "kiro", Name: "Kiro", own: true}
	var resets string
	if m := kiroHead.FindStringSubmatch(out); m != nil {
		if t, err := time.ParseInLocation(time.DateOnly, m[1], time.Local); err == nil {
			resets = t.UTC().Format(time.RFC3339)
		}
		a.Plan = strings.TrimPrefix(strings.TrimSpace(m[2]), "KIRO ")
	}
	add := func(name, group, used, total, resetsAt string) {
		u, err1 := strconv.ParseFloat(used, 64)
		t, err2 := strconv.ParseFloat(total, 64)
		if err1 == nil && err2 == nil && t > 0 {
			a.Windows = append(a.Windows, Window{Name: name, Group: group, Used: u / t * 100, ResetsAt: resetsAt})
		}
	}
	if m := kiroPlan.FindStringSubmatch(out); m != nil {
		add("Monthly", "", m[1], m[2], resets)
	}
	for _, m := range kiroBonus.FindAllStringSubmatch(out, -1) {
		add("Expires "+m[4]+"d", strings.TrimSpace(m[1]), m[2], m[3], "")
	}
	return a, len(a.Windows) > 0
}
