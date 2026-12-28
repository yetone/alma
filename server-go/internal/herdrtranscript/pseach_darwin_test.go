package herdrtranscript

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func psOut(args ...string) string {
	out, _ := exec.Command("ps", args...).Output()
	return string(out)
}

// psEachPid prints what one ps over the whole list prints, and asks ps
// again only for a pid it hasn't seen.
func TestPsEachPidMatchesPs(t *testing.T) {
	psCache.mu.Lock()
	previous := psCache.m
	psCache.m = nil
	psCache.mu.Unlock()
	t.Cleanup(func() {
		psCache.mu.Lock()
		psCache.m = previous
		psCache.mu.Unlock()
	})
	var kids []*exec.Cmd
	for i := 0; i < 3; i++ {
		c := exec.Command("sleep", "30")
		c.Env = append(os.Environ(), "HERDR_PANE_ID=w1:p"+strconv.Itoa(i))
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		kids = append(kids, c)
	}
	defer func() {
		for _, c := range kids {
			_ = c.Process.Kill()
			_ = c.Wait()
		}
	}()
	pids := []string{strconv.Itoa(kids[2].Process.Pid), strconv.Itoa(os.Getpid()), strconv.Itoa(kids[0].Process.Pid), "1", strconv.Itoa(kids[1].Process.Pid), "99998"}
	list := strings.Join(pids, ",")
	for _, head := range [][]string{
		{"-ww", "-E", "-o", "pid=,lstart=,command="},
		{"-ww", "-E", "-o", "pid=,command="},
		{"-ww", "-E", "-o", "command="},
	} {
		calls := 0
		one := func(a []string) string { calls++; return psOut(a...) }
		args := append(append([]string(nil), head...), "-p", list)
		got, ok := psEachPid(args, one)
		if !ok {
			t.Fatalf("%q: not split", args)
		}
		want := psOut(args...)
		if got != want {
			t.Fatalf("%q:\ngot  %q\nwant %q", args, got, want)
		}
		if lines := strings.Count(want, "\n"); calls != lines || lines < 4 {
			t.Fatalf("%q: %d ps runs for %d lines", args, calls, lines)
		}
		calls = 0
		if again, _ := psEachPid(args, one); again != want || calls != 0 {
			t.Fatalf("%q: again %d runs, %q", args, calls, again)
		}
		// A process that ended is dropped; a new one is asked for alone.
		_ = kids[0].Process.Kill()
		_ = kids[0].Wait()
		c := exec.Command("sleep", "30")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		kids[0] = c
		args[len(args)-1] = list + "," + strconv.Itoa(c.Process.Pid)
		got, _ = psEachPid(args, one)
		if want := psOut(args...); got != want || calls != 1 {
			t.Fatalf("%q: %d runs\ngot  %q\nwant %q", args, calls, got, want)
		}
	}
	if _, ok := psEachPid([]string{"-o", "pid=", "-p", "1"}, nil); ok {
		t.Fatal("one pid split")
	}
	for _, bad := range []string{"1,x", "1,", "1,0", "1,100000"} {
		if _, ok := psEachPid([]string{"-o", "pid=", "-p", bad}, nil); ok {
			t.Fatalf("%q split", bad)
		}
	}
}
