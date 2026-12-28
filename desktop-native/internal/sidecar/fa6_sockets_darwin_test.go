package sidecar

import (
	"net"
	"os"
	"slices"
	"testing"
)

func TestFa6DarwinSocketOwner(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	if pid := fa6ListenerPid(port); pid != os.Getpid() {
		t.Fatalf("owner %d, want %d", pid, os.Getpid())
	}
	if !slices.Contains(fa6ListenPorts(os.Getpid()), port) {
		t.Fatal("missing listening socket")
	}
}
