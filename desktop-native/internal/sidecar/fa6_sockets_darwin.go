package sidecar

import (
	"context"
	"encoding/binary"
	"net"
	"syscall"
	"time"

	"github.com/ebitengine/purego"
)

// Even lsof -iTCP walks vnode paths on Darwin, which can wait on unrelated
// filesystem I/O. Ask libproc only about descriptors already typed as sockets.
// Other users' processes may be inaccessible. Never infer ownership on error.
func init() {
	fa6MacListeners = func(pid int) []fa6Listener {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return fa6BoundedLookup(ctx, func() []fa6Listener { return fa6Sockets(ctx, pid) })
	}
}

func fa6Sockets(ctx context.Context, pid int) []fa6Listener {
	list, e1 := purego.Dlsym(purego.RTLD_DEFAULT, "proc_listallpids")
	info, e2 := purego.Dlsym(purego.RTLD_DEFAULT, "proc_pidinfo")
	fdInfo, e3 := purego.Dlsym(purego.RTLD_DEFAULT, "proc_pidfdinfo")
	if e1 != nil || e2 != nil || e3 != nil {
		return nil
	}
	// Darwin <libproc.h> and <sys/proc_info.h>.
	type descriptor struct{ fd, kind int32 }
	var listPids func(*int32, int32) int32
	var listFDs func(int32, int32, uint64, *descriptor, int32) int32
	var socketInfo func(int32, int32, int32, *byte, int32) int32
	purego.RegisterFunc(&listPids, list)
	purego.RegisterFunc(&listFDs, info)
	purego.RegisterFunc(&socketInfo, fdInfo)
	pids := []int32{int32(pid)}
	if pid == 0 {
		n := listPids(nil, 0)
		if n <= 0 {
			return nil
		}
		pids = make([]int32, n+128)
		n = listPids(&pids[0], int32(4*len(pids)))
		if n <= 0 || int(n) > len(pids) {
			return nil
		}
		pids = pids[:n]
	}
	const (
		listFD        = 1 // PROC_PIDLISTFDS
		socketFD      = 2 // PROX_FDTYPE_SOCKET
		socketDetails = 3 // PROC_PIDFDSOCKETINFO
	)
	var listeners []fa6Listener
	var buf [792]byte // struct socket_fdinfo, 64-bit Darwin
	var fds []descriptor
	for _, p := range pids {
		if ctx.Err() != nil {
			return nil
		}
		if p <= 1 {
			continue
		}
		size := listFDs(p, listFD, 0, nil, 0)
		if size <= 0 {
			continue
		}
		if size > int32(len(fds))*8 {
			fds = make([]descriptor, size/8+32)
		}
		n := listFDs(p, listFD, 0, &fds[0], int32(len(fds)*8))
		if n <= 0 || n > int32(len(fds)*8) {
			continue
		}
		for _, f := range fds[:n/8] {
			if f.kind != socketFD || f.fd < 0 {
				continue
			}
			if socketInfo(p, f.fd, socketDetails, &buf[0], int32(len(buf))) != int32(len(buf)) {
				continue
			}
			if port := fa6TCPPort(buf[:]); port != 0 {
				listeners = append(listeners, fa6Listener{port, int(p)})
			}
		}
	}
	return listeners
}

// Offsets from socket_fdinfo.psi and soi_proto.pri_tcp.tcpsi_ini.
// The port and address use network byte order, the remaining fields native.
func fa6TCPPort(b []byte) int {
	if len(b) != 792 || binary.LittleEndian.Uint32(b[256:]) != 2 || // soi_kind == SOCKINFO_TCP
		binary.LittleEndian.Uint32(b[344:]) != 1 { // tcpsi_state == TSI_S_LISTEN
		return 0
	}
	ip := net.IP(b[312:328])                     // insi_laddr
	switch binary.LittleEndian.Uint32(b[184:]) { // soi_family
	case syscall.AF_INET:
		ip = ip[12:]
	case syscall.AF_INET6:
	default:
		return 0
	}
	if !ip.IsUnspecified() && !ip.Equal(net.IPv4(127, 0, 0, 1)) {
		return 0
	}
	return int(binary.BigEndian.Uint16(b[268:])) // insi_lport
}
