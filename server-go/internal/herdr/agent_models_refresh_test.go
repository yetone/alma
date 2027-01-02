package herdr

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAgentModelsRefreshParam(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	var clockMu sync.Mutex
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	var calls atomic.Int32
	var replyMu sync.Mutex
	reply := "gemini-4-pro\tGemini 4 Pro\n"
	none := ""
	makeSvc := func() *Service {
		s := &Service{DataDir: dir, now: clock}
		s.models.roots = func(cwd string) AgentConfigRoots {
			return AgentConfigRoots{Env: map[string]string{}, Home: home, Cwd: cwd, Managed: &none}
		}
		s.models.list = func(name string, args ...string) (string, error) {
			calls.Add(1)
			replyMu.Lock()
			out := reply
			replyMu.Unlock()
			return out, nil
		}
		return s
	}
	get := func(s *Service, q string) string {
		w := httptest.NewRecorder()
		if err := s.agentModelsRoute(w, httptest.NewRequest("GET", "/api/herdr/models"+q, nil), nil, false); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(w.Body.String())
	}

	s := makeSvc()
	// 1. Prime fresh (<300s) cache.
	if got := get(s, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-pro"`) || strings.Contains(got, `"loading"`) {
		t.Fatalf("initial prime: %s", got)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 call, got %d", calls.Load())
	}
	// Non-refresh call hits fresh cache with zero extra CLI runs.
	replyMu.Lock()
	reply = "gemini-4-ultra\tGemini 4 Ultra\n"
	replyMu.Unlock()
	if got := get(s, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-pro"`) || calls.Load() != 1 {
		t.Fatalf("fresh cache should be hit without refresh: calls=%d body=%s", calls.Load(), got)
	}

	// 2. ?refresh=1 (even combined with fast=1) bypasses fresh cache synchronously and persists to disk.
	gotRefresh1 := get(s, "?agent=agy&fast=1&refresh=1")
	if !strings.Contains(gotRefresh1, `"id":"gemini-4-ultra"`) || strings.Contains(gotRefresh1, `"gemini-4-pro"`) || strings.Contains(gotRefresh1, `"loading"`) {
		t.Fatalf("refresh=1 failed: %s", gotRefresh1)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 calls after refresh=1, got %d", calls.Load())
	}

	// Fresh Service reloads persisted refreshed models from disk with 0 extra CLI runs.
	sReloaded := makeSvc()
	if got := get(sReloaded, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-ultra"`) || calls.Load() != 2 {
		t.Fatalf("reloaded disk cache should have refreshed models: calls=%d body=%s", calls.Load(), got)
	}

	// 3. ?refresh=true also forces a fresh synchronous fetch.
	replyMu.Lock()
	reply = "gemini-4-neon\tGemini 4 Neon\n"
	replyMu.Unlock()
	gotRefreshTrue := get(sReloaded, "?agent=agy&refresh=true")
	if !strings.Contains(gotRefreshTrue, `"id":"gemini-4-neon"`) || strings.Contains(gotRefreshTrue, `"loading"`) || calls.Load() != 3 {
		t.Fatalf("refresh=true failed: calls=%d body=%s", calls.Load(), gotRefreshTrue)
	}

	// 4. Concurrency: an older in-flight non-refresh run finishing AFTER a newer refresh=1 run
	// must NOT be reused by refresh=1 and must NOT overwrite memory or disk cache.
	staleStarted := make(chan struct{})
	releaseStale := make(chan struct{})
	var raceCalls atomic.Int32
	sRace := &Service{DataDir: t.TempDir(), now: clock}
	sRace.models.roots = func(cwd string) AgentConfigRoots {
		return AgentConfigRoots{Env: map[string]string{}, Home: home, Cwd: cwd, Managed: &none}
	}
	sRace.models.list = func(name string, args ...string) (string, error) {
		n := raceCalls.Add(1)
		if n == 1 {
			close(staleStarted)
			<-releaseStale
			return "stale-old-model\tStale Old\n", nil
		}
		return "fresh-new-model\tFresh New\n", nil
	}

	staleDone := make(chan string, 1)
	go func() { staleDone <- get(sRace, "?agent=agy") }()
	<-staleStarted

	// Refresh arrives while stale run 1 is still in-flight; must launch run 2 and return fresh models.
	freshGot := get(sRace, "?agent=agy&refresh=1")
	if !strings.Contains(freshGot, `"id":"fresh-new-model"`) || strings.Contains(freshGot, `"loading"`) {
		t.Fatalf("concurrent refresh=1 did not return fresh model: %s", freshGot)
	}
	if raceCalls.Load() != 2 {
		t.Fatalf("expected refresh=1 to start a 2nd run, got %d", raceCalls.Load())
	}

	// Now allow stale run 1 to finish after run 2 already committed.
	close(releaseStale)
	staleBody := <-staleDone
	if !strings.Contains(staleBody, `"id":"fresh-new-model"`) || strings.Contains(staleBody, `"stale-old-model"`) {
		t.Fatalf("superseded waiter received stale model instead of newer committed list: %s", staleBody)
	}

	// Both memory cache and reloaded disk cache must still hold fresh-new-model, never stale-old-model.
	afterRace := get(sRace, "?agent=agy")
	if !strings.Contains(afterRace, `"id":"fresh-new-model"`) || strings.Contains(afterRace, `"stale-old-model"`) || raceCalls.Load() != 2 {
		t.Fatalf("stale run overwrote memory cache: calls=%d body=%s", raceCalls.Load(), afterRace)
	}
	sRaceReload := &Service{DataDir: sRace.DataDir, now: clock}
	sRaceReload.models.roots = sRace.models.roots
	sRaceReload.models.list = func(name string, args ...string) (string, error) {
		t.Fatalf("reloaded disk cache should have hit without running CLI")
		return "", nil
	}
	reloadedRace := get(sRaceReload, "?agent=agy")
	if !strings.Contains(reloadedRace, `"id":"fresh-new-model"`) || strings.Contains(reloadedRace, `"stale-old-model"`) {
		t.Fatalf("stale run overwrote disk cache: %s", reloadedRace)
	}
}

func TestAgentModelsAgyTokenInvalidation(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	agyDir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(agyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tokenFile := filepath.Join(agyDir, "antigravity-oauth-token")

	var clockMu sync.Mutex
	now := time.Date(2026, 12, 30, 14, 0, 0, 0, time.UTC)
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	var envMu sync.Mutex
	env := map[string]string{}
	var calls atomic.Int32
	var replyMu sync.Mutex
	reply := "gemini-keyring\tGemini Keyring\n"
	none := ""

	makeSvc := func() *Service {
		s := &Service{DataDir: dir, now: clock}
		s.models.roots = func(cwd string) AgentConfigRoots {
			envMu.Lock()
			cp := make(map[string]string, len(env))
			for k, v := range env {
				cp[k] = v
			}
			envMu.Unlock()
			return AgentConfigRoots{Env: cp, Home: home, Cwd: cwd, Managed: &none}
		}
		s.models.list = func(name string, args ...string) (string, error) {
			calls.Add(1)
			replyMu.Lock()
			out := reply
			replyMu.Unlock()
			return out, nil
		}
		return s
	}
	get := func(s *Service, q string) string {
		w := httptest.NewRecorder()
		if err := s.agentModelsRoute(w, httptest.NewRequest("GET", "/api/herdr/models"+q, nil), nil, false); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(w.Body.String())
	}

	// 1. Keyring-only host (no antigravity-oauth-token file): works cleanly without error and caches.
	s1 := makeSvc()
	if fp := agyTokenFingerprint(s1.models.roots("")); fp != "" {
		t.Fatalf("missing token should have empty fingerprint, got %q", fp)
	}
	if got := get(s1, "?agent=agy"); !strings.Contains(got, `"id":"gemini-keyring"`) || calls.Load() != 1 {
		t.Fatalf("keyring-only initial fetch: calls=%d body=%s", calls.Load(), got)
	}
	if got := get(s1, "?agent=agy"); !strings.Contains(got, `"id":"gemini-keyring"`) || calls.Load() != 1 {
		t.Fatalf("keyring-only cache hit: calls=%d body=%s", calls.Load(), got)
	}

	// 2. Write token for Account A (Pro models): invalidates old empty-fingerprint cache and caches under token A.
	if err := os.WriteFile(tokenFile, []byte(`{"access_token":"account-a-pro"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tA := time.Date(2026, 12, 30, 10, 0, 0, 123456700, time.UTC)
	if err := os.Chtimes(tokenFile, tA, tA); err != nil {
		t.Fatal(err)
	}
	fpA := agyTokenFingerprint(s1.models.roots(""))
	if fpA == "" {
		t.Fatal("expected non-empty fingerprint for token A")
	}
	replyMu.Lock()
	reply = "gemini-4-pro\tGemini 4 Pro\n"
	replyMu.Unlock()
	if got := get(s1, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-pro"`) || calls.Load() != 2 {
		t.Fatalf("token A fetch: calls=%d body=%s", calls.Load(), got)
	}
	// Unchanged token hits cache in-memory AND across disk reload (0 extra CLI calls).
	if got := get(s1, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-pro"`) || calls.Load() != 2 {
		t.Fatalf("unchanged token A should hit memory cache: calls=%d body=%s", calls.Load(), got)
	}
	s2 := makeSvc()
	if got := get(s2, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-pro"`) || calls.Load() != 2 {
		t.Fatalf("unchanged token A should hit disk cache: calls=%d body=%s", calls.Load(), got)
	}
	// Effort lookup sees cached Account A models while token A is active.
	if cached := s2.cachedListedModels("", fpA, "agy", "models"); len(cached) != 1 || cached[0].ID != "gemini-4-pro" {
		t.Fatalf("cachedListedModels under token A: %+v", cached)
	}

	// 3. Switch account in-place: overwrite antigravity-oauth-token with Account B (different mtime & size -> Ultra models).
	if err := os.WriteFile(tokenFile, []byte(`{"access_token":"account-b-ultra-tier-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tB := tA.Add(2 * time.Minute)
	if err := os.Chtimes(tokenFile, tB, tB); err != nil {
		t.Fatal(err)
	}
	fpB := agyTokenFingerprint(s2.models.roots(""))
	if fpB == "" || fpB == fpA {
		t.Fatalf("expected distinct fingerprint for token B: fpA=%q fpB=%q", fpA, fpB)
	}
	// Effort lookup must immediately refuse old-account cached models.
	if cached := s2.cachedListedModels("", fpB, "agy", "models"); len(cached) != 0 {
		t.Fatalf("cachedListedModels must reject mismatched fingerprint: %+v", cached)
	}
	// Non-refresh fast=1 MUST treat token switch as cache MISS (loading=true, models=[]), NOT SWR returning Pro models!
	gate := make(chan struct{})
	s2.models.list = func(name string, args ...string) (string, error) {
		calls.Add(1)
		<-gate
		return "gemini-4-ultra\tGemini 4 Ultra\n", nil
	}
	fastSwitched := get(s2, "?agent=agy&fast=1")
	if !strings.Contains(fastSwitched, `"models":[]`) || !strings.Contains(fastSwitched, `"loading":true`) || strings.Contains(fastSwitched, "gemini-4-pro") {
		t.Fatalf("fast=1 after token switch must miss, not serve old-account SWR: %s", fastSwitched)
	}
	fullDone := make(chan string, 1)
	go func() { fullDone <- get(s2, "?agent=agy") }()
	close(gate)
	fullSwitched := <-fullDone
	if !strings.Contains(fullSwitched, `"id":"gemini-4-ultra"`) || strings.Contains(fullSwitched, "gemini-4-pro") || calls.Load() != 3 {
		t.Fatalf("token B full fetch: calls=%d body=%s", calls.Load(), fullSwitched)
	}

	// 4. Across simulated restart (disk cache holds token B / Ultra): modify token to Account C BEFORE new Service reads disk cache.
	if err := os.WriteFile(tokenFile, []byte(`{"access_token":"account-c"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tC := tB.Add(2 * time.Minute)
	if err := os.Chtimes(tokenFile, tC, tC); err != nil {
		t.Fatal(err)
	}
	replyMu.Lock()
	reply = "gemini-4-neon-c\tGemini 4 Neon C\n"
	replyMu.Unlock()
	s3 := makeSvc()
	if got := get(s3, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-neon-c"`) || strings.Contains(got, "gemini-4-ultra") || calls.Load() != 4 {
		t.Fatalf("disk reload after token switch must invalidate immediately: calls=%d body=%s", calls.Load(), got)
	}

	// 5. ANTIGRAVITY_APP_DATA_DIR takes precedence over ~/.gemini/antigravity-cli.
	customDir := filepath.Join(dir, "custom-agy")
	if err := os.MkdirAll(customDir, 0o755); err != nil {
		t.Fatal(err)
	}
	customToken := filepath.Join(customDir, "antigravity-oauth-token")
	if err := os.WriteFile(customToken, []byte(`{"access_token":"custom-dir-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tCustom := tC.Add(2 * time.Minute)
	if err := os.Chtimes(customToken, tCustom, tCustom); err != nil {
		t.Fatal(err)
	}
	envMu.Lock()
	env["ANTIGRAVITY_APP_DATA_DIR"] = customDir
	envMu.Unlock()
	replyMu.Lock()
	reply = "gemini-custom-dir\tGemini Custom Dir\n"
	replyMu.Unlock()
	if got := get(s3, "?agent=agy"); !strings.Contains(got, `"id":"gemini-custom-dir"`) || calls.Load() != 5 {
		t.Fatalf("ANTIGRAVITY_APP_DATA_DIR token precedence failed: calls=%d body=%s", calls.Load(), got)
	}

	// 6. Two distinct app data dirs with identical mtime AND byte size must produce distinct fingerprints
	// and invalidate the cache without persisting raw user directory paths on disk.
	customDir2 := filepath.Join(dir, "custom-agy-2")
	if err := os.MkdirAll(customDir2, 0o755); err != nil {
		t.Fatal(err)
	}
	customToken2 := filepath.Join(customDir2, "antigravity-oauth-token")
	if err := os.WriteFile(customToken2, []byte(`{"access_token":"custom-dir-token"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(customToken2, tCustom, tCustom); err != nil {
		t.Fatal(err)
	}
	fpCustom1 := agyTokenFingerprint(s3.models.roots(""))
	envMu.Lock()
	env["ANTIGRAVITY_APP_DATA_DIR"] = customDir2
	envMu.Unlock()
	fpCustom2 := agyTokenFingerprint(s3.models.roots(""))
	if fpCustom2 == "" || fpCustom2 == fpCustom1 {
		t.Fatalf("identical mtime+size in different dirs collided: fp1=%q fp2=%q", fpCustom1, fpCustom2)
	}
	replyMu.Lock()
	reply = "gemini-custom-dir-2\tGemini Custom Dir 2\n"
	replyMu.Unlock()
	if got := get(s3, "?agent=agy"); !strings.Contains(got, `"id":"gemini-custom-dir-2"`) || calls.Load() != 6 {
		t.Fatalf("distinct dir with equal mtime+size did not invalidate cache: calls=%d body=%s", calls.Load(), got)
	}
	diskBytes, err := os.ReadFile(filepath.Join(dir, "herdr", "agent-models-cache.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(diskBytes), "custom-agy-2") {
		t.Fatalf("disk cache leaked raw directory path in fingerprint: %s", string(diskBytes))
	}
}

func TestAgentModelsRefreshSingleflightCoalesces(t *testing.T) {
	dir, none := t.TempDir(), ""
	home := filepath.Join(dir, "home")
	var calls atomic.Int32
	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	secondEntered := make(chan struct{})
	releaseSecond := make(chan struct{})

	s := &Service{DataDir: dir}
	s.models.roots = func(cwd string) AgentConfigRoots {
		return AgentConfigRoots{Env: map[string]string{}, Home: home, Cwd: cwd, Managed: &none}
	}
	s.models.list = func(name string, args ...string) (string, error) {
		n := calls.Add(1)
		switch n {
		case 1:
			close(firstEntered)
			<-releaseFirst
			return "model-v1\tModel V1\n", nil
		case 2:
			close(secondEntered)
			<-releaseSecond
			return "model-v2\tModel V2\n", nil
		default:
			return "unexpected\tUnexpected\n", nil
		}
	}
	get := func(q string) string {
		w := httptest.NewRecorder()
		if err := s.agentModelsRoute(w, httptest.NewRequest("GET", "/api/herdr/models"+q, nil), nil, false); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(w.Body.String())
	}

	// 1. 20 concurrent ?refresh=1 requests must coalesce into a single CLI invocation.
	const n = 20
	results := make(chan string, n)
	for range n {
		go func() { results <- get("?agent=agy&refresh=1") }()
	}
	<-firstEntered
	time.Sleep(30 * time.Millisecond)
	if got := calls.Load(); got != 1 {
		t.Fatalf("concurrent refresh=1 spawned %d CLI runs, want 1", got)
	}
	close(releaseFirst)
	for range n {
		body := <-results
		if !strings.Contains(body, `"id":"model-v1"`) || strings.Contains(body, `"loading"`) {
			t.Fatalf("coalesced refresh waiter got unexpected body: %s", body)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected total 1 CLI run after 20 concurrent refreshes, got %d", got)
	}

	// 2. An ordinary non-forced run in-flight is superseded ONCE by refresh=1,
	// and additional concurrent refresh=1 requests coalesce onto that single forced run.
	calls.Store(0)
	firstEntered = make(chan struct{})
	releaseFirst = make(chan struct{})
	s2 := &Service{DataDir: t.TempDir()}
	s2.models.roots = s.models.roots
	s2.models.list = func(name string, args ...string) (string, error) {
		k := calls.Add(1)
		if k == 1 {
			close(firstEntered)
			<-releaseFirst
			return "model-swr\tModel SWR\n", nil
		}
		if k == 2 {
			close(secondEntered)
			<-releaseSecond
			return "model-forced\tModel Forced\n", nil
		}
		return "model-extra\tModel Extra\n", nil
	}
	get2 := func(q string) string {
		w := httptest.NewRecorder()
		if err := s2.agentModelsRoute(w, httptest.NewRequest("GET", "/api/herdr/models"+q, nil), nil, false); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(w.Body.String())
	}

	swrDone := make(chan string, 1)
	go func() { swrDone <- get2("?agent=agy") }()
	<-firstEntered

	forcedResults := make(chan string, 10)
	for range 10 {
		go func() { forcedResults <- get2("?agent=agy&refresh=1") }()
	}
	<-secondEntered
	time.Sleep(30 * time.Millisecond)
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected 1 SWR + 1 coalesced forced run (2 total), got %d", got)
	}
	// Release SWR first while forced run is still active: SWR waiter must follow the forced run!
	close(releaseFirst)
	time.Sleep(20 * time.Millisecond)
	close(releaseSecond)

	for range 10 {
		body := <-forcedResults
		if !strings.Contains(body, `"id":"model-forced"`) {
			t.Fatalf("forced waiter got unexpected body: %s", body)
		}
	}
	swrBody := <-swrDone
	if !strings.Contains(swrBody, `"id":"model-forced"`) || strings.Contains(swrBody, `"model-swr"`) {
		t.Fatalf("superseded SWR waiter finishing before forced run must follow forced result: %s", swrBody)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected total 2 CLI runs, got %d", got)
	}
}

func TestAgentModelsRefreshWaitCoversSlowCLI(t *testing.T) {
	if listWait != 25*time.Second || listRefreshWait != listTimeout+5*time.Second {
		t.Fatalf("unexpected defaults: listWait=%v listRefreshWait=%v", listWait, listRefreshWait)
	}
	origWait, origRefreshWait := listWait, listRefreshWait
	listWait = 25 * time.Millisecond
	listRefreshWait = 500 * time.Millisecond
	t.Cleanup(func() {
		listWait = origWait
		listRefreshWait = origRefreshWait
	})

	newSvc := func(delay time.Duration) *Service {
		dir, none := t.TempDir(), ""
		s := &Service{DataDir: dir}
		s.models.roots = func(cwd string) AgentConfigRoots {
			return AgentConfigRoots{Env: map[string]string{}, Home: filepath.Join(dir, "home"), Cwd: cwd, Managed: &none}
		}
		s.models.list = func(name string, args ...string) (string, error) {
			time.Sleep(delay)
			return "slow-model\tSlow Model\n", nil
		}
		return s
	}
	get := func(s *Service, q string) string {
		w := httptest.NewRecorder()
		if err := s.agentModelsRoute(w, httptest.NewRequest("GET", "/api/herdr/models"+q, nil), nil, false); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(w.Body.String())
	}

	// Ordinary cold request times out at listWait (25ms) -> loading:true.
	s1 := newSvc(100 * time.Millisecond)
	if got := get(s1, "?agent=agy"); !strings.Contains(got, `"loading":true`) || strings.Contains(got, "slow-model") {
		t.Fatalf("ordinary cold request should time out at listWait: %s", got)
	}
	for range 200 {
		s1.models.mu.Lock()
		n := len(s1.models.inflight)
		s1.models.mu.Unlock()
		if n == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Explicit refresh=1 waits up to listRefreshWait (500ms) and returns full list in one round trip.
	s2 := newSvc(100 * time.Millisecond)
	if got := get(s2, "?agent=agy&refresh=1"); !strings.Contains(got, `"id":"slow-model"`) || strings.Contains(got, `"loading"`) {
		t.Fatalf("refresh=1 should wait up to listRefreshWait and return fresh models: %s", got)
	}
}

func TestAgentModelsSupersededWaiterNeverCrossesFingerprints(t *testing.T) {
	dir, none := t.TempDir(), ""
	home := filepath.Join(dir, "home")
	agyDir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(agyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tokenFile := filepath.Join(agyDir, "antigravity-oauth-token")
	tA := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	if err := os.WriteFile(tokenFile, []byte(`{"access_token":"acct-a"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tokenFile, tA, tA); err != nil {
		t.Fatal(err)
	}

	enteredA := make(chan struct{})
	releaseA := make(chan struct{})
	var calls atomic.Int32
	s := &Service{DataDir: dir}
	s.models.roots = func(cwd string) AgentConfigRoots {
		return AgentConfigRoots{Env: map[string]string{}, Home: home, Cwd: cwd, Managed: &none}
	}
	s.models.list = func(name string, args ...string) (string, error) {
		if calls.Add(1) == 1 {
			close(enteredA)
			<-releaseA
			return "model-acct-a\tModel A\n", nil
		}
		return "model-acct-b\tModel B\n", nil
	}
	get := func(q string) string {
		w := httptest.NewRecorder()
		if err := s.agentModelsRoute(w, httptest.NewRequest("GET", "/api/herdr/models"+q, nil), nil, false); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(w.Body.String())
	}

	doneA := make(chan string, 1)
	go func() { doneA <- get("?agent=agy") }()
	<-enteredA

	// Account switches to B while A is still in-flight; B finishes and commits first.
	tB := tA.Add(time.Minute)
	if err := os.WriteFile(tokenFile, []byte(`{"access_token":"acct-b-longer"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tokenFile, tB, tB); err != nil {
		t.Fatal(err)
	}
	gotB := get("?agent=agy")
	if !strings.Contains(gotB, `"id":"model-acct-b"`) {
		t.Fatalf("account B fetch failed: %s", gotB)
	}

	// Release A: waiter A must NOT be substituted with B's models, and cache must keep B.
	close(releaseA)
	gotA := <-doneA
	if !strings.Contains(gotA, `"id":"model-acct-a"`) || strings.Contains(gotA, `"model-acct-b"`) {
		t.Fatalf("superseded waiter crossed fingerprints: %s", gotA)
	}
	if gotAfter := get("?agent=agy"); !strings.Contains(gotAfter, `"id":"model-acct-b"`) || strings.Contains(gotAfter, `"model-acct-a"`) {
		t.Fatalf("stale account A overwrote account B cache: %s", gotAfter)
	}
}

func TestAgentModelsAgyPerAccountCacheUnifiedAndLRU(t *testing.T) {
	dir, none := t.TempDir(), ""
	home := filepath.Join(dir, "home")
	agyDir := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(agyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	legacyFile := filepath.Join(agyDir, "antigravity-oauth-token")
	unifiedFile := filepath.Join(agyDir, "antigravity-oauth-token-unified")

	writeToken := func(path, email, refresh, access string, mod time.Time) {
		t.Helper()
		payload := `{"auth_method":"consumer","id_token_email":"` + email + `","token":{"access_token":"` + access + `","refresh_token":"` + refresh + `"}}`
		if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}

	var clockMu sync.Mutex
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		now = now.Add(d)
		return now
	}
	var calls atomic.Int32
	var replyMu sync.Mutex
	reply := "gemini-4-neon-high\tGemini Neon (High)\n"
	var failErr error

	makeSvc := func() *Service {
		s := &Service{DataDir: dir, now: getNow}
		s.models.roots = func(cwd string) AgentConfigRoots {
			return AgentConfigRoots{Env: map[string]string{}, Home: home, Cwd: cwd, Managed: &none}
		}
		s.models.list = func(name string, args ...string) (string, error) {
			calls.Add(1)
			replyMu.Lock()
			out, err := reply, failErr
			replyMu.Unlock()
			return out, err
		}
		return s
	}
	get := func(s *Service, q string) string {
		w := httptest.NewRecorder()
		if err := s.agentModelsRoute(w, httptest.NewRequest("GET", "/api/herdr/models"+q, nil), nil, false); err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(w.Body.String())
	}

	// 1. Account A initial fetch.
	writeToken(legacyFile, "Ultra@Example.com", "rt-ultra-1", "acc-1", getNow())
	s1 := makeSvc()
	if got := get(s1, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-neon-high"`) || calls.Load() != 1 {
		t.Fatalf("account A initial fetch: calls=%d body=%s", calls.Load(), got)
	}

	// 2. Hourly OAuth access_token refresh changes mtime/size/access_token ONLY -> 0 extra CLI calls!
	writeToken(legacyFile, "ultra@example.com", "rt-ultra-1", "acc-2-much-longer-refreshed-token", advance(30*time.Minute))
	if got := get(s1, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-neon-high"`) || calls.Load() != 1 {
		t.Fatalf("hourly access_token refresh should stay cache hit: calls=%d body=%s", calls.Load(), got)
	}

	// 3. Switch to Account B (Free) -> 1 CLI call, does NOT evict Account A's slot.
	writeToken(legacyFile, "free@example.com", "rt-free-1", "acc-b-1", advance(time.Minute))
	replyMu.Lock()
	reply = "gemini-helium-high\tGemini Helium (High)\n"
	replyMu.Unlock()
	if got := get(s1, "?agent=agy"); !strings.Contains(got, `"id":"gemini-helium-high"`) || calls.Load() != 2 {
		t.Fatalf("account B initial fetch: calls=%d body=%s", calls.Load(), got)
	}

	// 4. Switch BACK to Account A (new mtime + new access_token) -> 0 extra CLI calls in memory AND after restart!
	writeToken(legacyFile, "ultra@example.com", "rt-ultra-1", "acc-3-reswitched", advance(time.Minute))
	if got := get(s1, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-neon-high"`) || calls.Load() != 2 {
		t.Fatalf("switch back to A should hit per-account memory cache: calls=%d body=%s", calls.Load(), got)
	}
	s2 := makeSvc()
	if got := get(s2, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-neon-high"`) || calls.Load() != 2 {
		t.Fatalf("switch back to A should hit per-account disk cache after restart: calls=%d body=%s", calls.Load(), got)
	}
	// Effort lookup sees Account A's slotted models.
	fpA := agyTokenFingerprint(s2.models.roots(""))
	if cached := s2.cachedListedModels("", fpA, "agy", "models"); len(cached) != 1 || cached[0].ID != "gemini-4-neon-high" {
		t.Fatalf("cachedListedModels under slotted A: %+v", cached)
	}

	// 5. Switch back to B after restart -> 0 extra CLI calls; explicit refresh=1 still forces live fetch.
	writeToken(legacyFile, "free@example.com", "rt-free-1", "acc-b-2", advance(time.Minute))
	if got := get(s2, "?agent=agy"); !strings.Contains(got, `"id":"gemini-helium-high"`) || calls.Load() != 2 {
		t.Fatalf("switch back to B after restart should hit disk cache: calls=%d body=%s", calls.Load(), got)
	}
	replyMu.Lock()
	reply = "gemini-helium-high\tGemini Helium (High)\ngemini-4-hydrogen-high\tGemini Hydrogen (High)\n"
	replyMu.Unlock()
	if got := get(s2, "?agent=agy&refresh=1"); !strings.Contains(got, `"id":"gemini-4-hydrogen-high"`) || calls.Load() != 3 {
		t.Fatalf("explicit refresh=1 on B should bypass per-account cache: calls=%d body=%s", calls.Load(), got)
	}

	// 6. Newer antigravity-oauth-token-unified supersedes older legacy token (agy 1.6.x).
	writeToken(unifiedFile, "unified@example.com", "rt-unified-1", "acc-u-1", advance(time.Minute))
	replyMu.Lock()
	reply = "gemini-4-unified\tGemini Unified\n"
	replyMu.Unlock()
	if got := get(s2, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-unified"`) || calls.Load() != 4 {
		t.Fatalf("newer unified token should take precedence: calls=%d body=%s", calls.Load(), got)
	}
	// Empty/whitespace id_token_email and nested token.refresh_token fall back to email and top-level refresh_token.
	if err := os.WriteFile(unifiedFile, []byte(`{"id_token_email":"  ","email":"Unified@Example.com","refresh_token":"rt-unified-1","token":{"access_token":"acc-u-2","refresh_token":""}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	tFallback := advance(time.Minute)
	if err := os.Chtimes(unifiedFile, tFallback, tFallback); err != nil {
		t.Fatal(err)
	}
	if got := get(s2, "?agent=agy"); !strings.Contains(got, `"id":"gemini-4-unified"`) || calls.Load() != 4 {
		t.Fatalf("empty id_token_email/nested refresh_token fallback should match existing account slot: calls=%d body=%s", calls.Load(), got)
	}
	// Disk cache must never leak emails or refresh tokens.
	diskBytes, err := os.ReadFile(filepath.Join(dir, "herdr", "agent-models-cache.json"))
	if err != nil {
		t.Fatal(err)
	}
	diskStr := string(diskBytes)
	for _, secret := range []string{"ultra@example.com", "free@example.com", "unified@example.com", "rt-ultra-1", "rt-free-1", "rt-unified-1"} {
		if strings.Contains(strings.ToLower(diskStr), strings.ToLower(secret)) {
			t.Fatalf("disk cache leaked sensitive value %q: %s", secret, diskStr)
		}
	}

	// 7. Same-account in-flight coalescing: refresh=1 joins already-running live fetch for same stable account.
	writeToken(unifiedFile, "coalesce@example.com", "rt-coalesce", "acc-c", advance(time.Minute))
	entered := make(chan struct{})
	release := make(chan struct{})
	var coalCalls atomic.Int32
	sCoal := makeSvc()
	sCoal.models.list = func(name string, args ...string) (string, error) {
		coalCalls.Add(1)
		close(entered)
		<-release
		return "gemini-coalesced\tGemini Coalesced\n", nil
	}
	ch1 := make(chan string, 1)
	ch2 := make(chan string, 1)
	go func() { ch1 <- get(sCoal, "?agent=agy") }()
	<-entered
	go func() { ch2 <- get(sCoal, "?agent=agy&refresh=1") }()
	time.Sleep(25 * time.Millisecond)
	close(release)
	r1, r2 := <-ch1, <-ch2
	if coalCalls.Load() != 1 || !strings.Contains(r1, "gemini-coalesced") || !strings.Contains(r2, "gemini-coalesced") {
		t.Fatalf("same-account refresh=1 should join live inflight: calls=%d r1=%s r2=%s", coalCalls.Load(), r1, r2)
	}

	// 8. listProblem lookup works under per-account slotted key.
	writeToken(unifiedFile, "broken@example.com", "rt-broken", "acc-err", advance(time.Minute))
	replyMu.Lock()
	reply, failErr = "", errors.New("exit status 1")
	replyMu.Unlock()
	if got := get(s2, "?agent=agy"); !strings.Contains(got, `"problem":`) {
		t.Fatalf("expected problem object for slotted account failure: %s", got)
	}
	replyMu.Lock()
	failErr = nil
	replyMu.Unlock()

	// 9. LRU cap: cycling 10 distinct accounts keeps <= maxSlottedModelsPerBase (8) entries on disk.
	sLRU := makeSvc()
	for i := range 10 {
		writeToken(unifiedFile, "lru"+strconv.Itoa(i)+"@example.com", "rt-lru-"+strconv.Itoa(i), "acc", advance(time.Minute))
		replyMu.Lock()
		reply = "model-lru-" + strconv.Itoa(i) + "\tLRU " + strconv.Itoa(i) + "\n"
		replyMu.Unlock()
		if got := get(sLRU, "?agent=agy"); !strings.Contains(got, "model-lru-"+strconv.Itoa(i)) {
			t.Fatalf("lru %d failed: %s", i, got)
		}
	}
	var disk modelsDiskFile
	b, err := os.ReadFile(filepath.Join(dir, "herdr", "agent-models-cache.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &disk); err != nil {
		t.Fatal(err)
	}
	slottedCount := 0
	for k := range disk.Entries {
		if strings.HasPrefix(k, "agy models@") {
			slottedCount++
		}
	}
	if slottedCount != maxSlottedModelsPerBase {
		t.Fatalf("expected %d LRU-capped agy account entries, got %d (%v)", maxSlottedModelsPerBase, slottedCount, disk.Entries)
	}
}

// OpenCode's internal Models(dir, true) caller must preserve unconditional
// supersession even when another forced refresh is already in flight, while
// user-facing ?refresh=1 coalesces concurrent forced refreshes.
func TestOpencodeAgainSupersedesInflightForcedRefresh(t *testing.T) {
	s := &Service{DataDir: t.TempDir()}
	s.models.roots = func(cwd string) AgentConfigRoots { return AgentConfigRoots{Cwd: cwd} }

	var calls atomic.Int32
	entered1 := make(chan struct{})
	release1 := make(chan struct{})
	entered2 := make(chan struct{})
	release2 := make(chan struct{})

	s.models.list = func(name string, args ...string) (string, error) {
		n := calls.Add(1)
		if n == 1 {
			close(entered1)
			<-release1
			return "openai/old-model\n", nil
		}
		if n == 2 {
			close(entered2)
			<-release2
			return "openai/just-added-model\n", nil
		}
		return "openai/unexpected\n", nil
	}

	oc := s.OpencodeModels()
	ch1 := make(chan []AgentModel, 1)
	ch2 := make(chan []AgentModel, 1)
	go func() { ch1 <- oc.Models("/proj", true) }()
	<-entered1
	go func() { ch2 <- oc.Models("/proj", true) }()
	select {
	case <-entered2:
	case <-time.After(2 * time.Second):
		t.Fatal("opencode again=true coalesced onto inflight forced run instead of superseding")
	}
	close(release2)
	got2 := <-ch2
	close(release1)
	<-ch1
	if calls.Load() != 2 {
		t.Fatalf("expected 2 opencode CLI calls for unconditional supersession, got %d", calls.Load())
	}
	if len(got2) != 1 || got2[0].ID != "openai/just-added-model" {
		t.Fatalf("superseding opencode call got %+v, want openai/just-added-model", got2)
	}
	// Verify newer superseding generation wins the cache even when older run finishes later.
	cached := oc.Models("/proj", false)
	if len(cached) != 1 || cached[0].ID != "openai/just-added-model" {
		t.Fatalf("older opencode run clobbered superseding cache: %+v", cached)
	}
}
