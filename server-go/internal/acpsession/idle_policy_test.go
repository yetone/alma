package acpsession

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

func keepDshConfig() SessionConfig {
	return SessionConfig{Command: "dsh", Args: []string{"--profile", "acp"}, Cwd: "/w"}
}

func TestDshIdleTTLDefaultAndResume(t *testing.T) {
	r := resumeRig(t)
	cfg := keepDshConfig()
	r.session("dsh-keep", cfg)
	// Past the generic ten minutes: still warm.
	r.advance(AcpIdleTTL + time.Minute)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 0 {
		t.Fatalf("DSH reaped before its own TTL: %v", got)
	}
	// One second short of the DSH TTL: still warm.
	r.advance(AcpDshIdleTTL - AcpIdleTTL - time.Minute - time.Second)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 0 {
		t.Fatalf("DSH reaped one second early: %v", got)
	}
	// At the DSH TTL it is parked and the next session resumes it.
	r.advance(time.Second)
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"dsh-keep:p"}) {
		t.Fatalf("DSH not reaped at its TTL: %v", got)
	}
	if r.m.Parked("dsh-keep:p") != "agent-sess-1" {
		t.Fatalf("parked %q", r.m.Parked("dsh-keep:p"))
	}
	r.session("dsh-keep", cfg)
	if len(r.spawns) != 2 || r.spawns[1].ResumeSessionID != "agent-sess-1" {
		t.Fatalf("DSH session was not resumed after the long TTL: %+v", r.spawns)
	}
}

func TestDshExplicitGlobalTTLOverridesDefault(t *testing.T) {
	r := resumeRig(t)
	r.m.d.IdleLimits = func() (time.Duration, int) { return 20 * time.Minute, 4 }
	r.session("dsh-short", keepDshConfig())
	r.advance(20*time.Minute - time.Second)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 0 {
		t.Fatalf("reaped inside the explicit global TTL: %v", got)
	}
	r.advance(time.Second)
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"dsh-short:p"}) {
		t.Fatalf("explicit global TTL did not apply to DSH: %v", got)
	}
}

func TestProviderIdleTTLSettingPrecedence(t *testing.T) {
	r := resumeRig(t)
	r.m.d.IdleLimits = func() (time.Duration, int) { return 15 * time.Minute, 4 }
	r.m.d.IdleTimeoutForProvider = func(id string) time.Duration {
		if id == "slow-provider" {
			return 2 * time.Hour
		}
		return 0
	}
	if _, err := r.m.GetOrCreate("custom-dsh", "slow-provider", keepDshConfig()); err != nil {
		t.Fatal(err)
	}
	codexCfg := SessionConfig{Command: "codex-acp", Cwd: "/w"}
	if _, err := r.m.GetOrCreate("custom-codex", "other", codexCfg); err != nil {
		t.Fatal(err)
	}
	r.advance(15*time.Minute - time.Second)
	if got := r.m.ReapIdle(r.m.d.Now()); len(got) != 0 {
		t.Fatalf("reaped inside the global TTL: %v", got)
	}
	r.advance(time.Second)
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"custom-codex:other"}) {
		t.Fatalf("global TTL should reap only the provider without an override: %v", got)
	}
	if !r.m.Has("custom-dsh", "slow-provider") {
		t.Fatal("per-provider override lost to the global TTL")
	}
	r.advance(105 * time.Minute)
	if got := r.m.ReapIdle(r.m.d.Now()); !reflect.DeepEqual(got, []string{"custom-dsh:slow-provider"}) {
		t.Fatalf("per-provider override did not reap at two hours: %v", got)
	}
}

func TestGlobalIdleCapStillBoundsDsh(t *testing.T) {
	r := resumeRig(t)
	cfg := keepDshConfig()
	for i := 0; i < AcpMaxIdleSessions+2; i++ {
		r.session(fmt.Sprintf("dsh-cap-%d", i), cfg)
		r.advance(time.Second)
	}
	r.advance(AcpMinIdleForCap + 10*time.Second)
	got := r.m.ReapIdle(r.m.d.Now())
	if !reflect.DeepEqual(got, []string{"dsh-cap-0:p", "dsh-cap-1:p"}) {
		t.Fatalf("global cap did not bound DSH sessions: %v", got)
	}
	for i := 0; i < AcpMaxIdleSessions+2; i++ {
		if want := i >= 2; r.m.Has(fmt.Sprintf("dsh-cap-%d", i), "p") != want {
			t.Fatalf("dsh-cap-%d alive=%v, want %v", i, !want, want)
		}
	}
}

func TestProviderIdleTimeoutsFromSettings(t *testing.T) {
	got := ProviderIdleTimeoutsFromSettings([]byte(`{"chat":{"acpIdleTimeoutMinutesByProvider":{"prov-dsh-1":120,"bad":"x","neg":-1,"big":99999,"huge":1e20,"frac":0.2,"zero":0}}}`))
	if got["prov-dsh-1"] != 120*time.Minute {
		t.Fatalf("prov-dsh-1 = %v", got["prov-dsh-1"])
	}
	if got["big"] != time.Duration(MaxIdleTimeoutMinutes)*time.Minute {
		t.Fatalf("big was not clamped: %v", got["big"])
	}
	if got["huge"] != time.Duration(MaxIdleTimeoutMinutes)*time.Minute {
		t.Fatalf("huge overflowed instead of clamping: %v", got["huge"])
	}
	if got["frac"] != time.Minute {
		t.Fatalf("frac was not clamped up: %v", got["frac"])
	}
	for _, bad := range []string{"bad", "neg", "zero"} {
		if _, ok := got[bad]; ok {
			t.Fatalf("junk entry %q accepted: %v", bad, got)
		}
	}
	if len(got) != 4 {
		t.Fatalf("unexpected entries: %v", got)
	}
	if ProviderIdleTimeoutsFromSettings([]byte(`{"chat":{}}`)) != nil {
		t.Fatal("empty settings should be nil")
	}
	if ProviderIdleTimeoutsFromSettings([]byte(`junk`)) != nil {
		t.Fatal("junk JSON should be nil")
	}
	ttl, maxIdle := IdleLimitsFromSettings([]byte(`{"chat":{"acpIdleTimeoutMinutes":1e20,"acpMaxIdleSessions":1e20}}`))
	if ttl != time.Duration(MaxIdleTimeoutMinutes)*time.Minute || maxIdle != MaxMaxIdleSessions {
		t.Fatalf("global limits overflowed: %v %v", ttl, maxIdle)
	}
}

func TestMixedTTLCapDoesNotEvictWarmDsh(t *testing.T) {
	r := resumeRig(t)
	r.session("dsh-long", keepDshConfig())
	r.advance(30 * time.Minute)
	for _, tid := range []string{"short-1", "short-2", "short-3", "short-4"} {
		if _, err := r.m.GetOrCreate(tid, "p", SessionConfig{Command: "codex-acp", Cwd: "/w"}); err != nil {
			t.Fatal(err)
		}
		r.advance(time.Second)
	}
	r.advance(15 * time.Minute)
	got := r.m.ReapIdle(r.m.d.Now())
	want := []string{"short-1:p", "short-2:p", "short-3:p", "short-4:p"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reaped %v, want %v", got, want)
	}
	if !r.m.Has("dsh-long", "p") {
		t.Fatal("warm DSH was evicted by expired short sessions")
	}
}
