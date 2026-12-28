//go:build windows && !sqlite3_dotlk

package vfs

import (
	"io"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/ncruces/go-sqlite3/internal/errutil"
	"github.com/ncruces/go-sqlite3/internal/sqlite3_wrap"
)

// Windows 10 before 1803 lacks VirtualAlloc2/MapViewOfFile3, so the
// normal WAL-index mapping into wasm memory cannot be created. Keep the
// WAL-index in private wasm memory and copy the header and hash tables
// through a regular MapViewOfFile, as v0.35 did.

const _WALINDEX_HDR_SIZE = 136
const allocationGranularity = 64 * 1024

type legacyView struct {
	addr uintptr
	data []byte
}

func mapLegacyView(f *os.File, offset int64, size int32) (legacyView, error) {
	maxSize := offset + int64(size)
	h, err := windows.CreateFileMapping(
		windows.Handle(f.Fd()), nil, windows.PAGE_READWRITE,
		uint32(maxSize>>32), uint32(maxSize), nil)
	if h == 0 {
		return legacyView{}, err
	}
	defer windows.CloseHandle(h)

	align := offset % allocationGranularity
	base := offset - align
	a, err := windows.MapViewOfFile(h, windows.FILE_MAP_WRITE,
		uint32(base>>32), uint32(base), uintptr(size)+uintptr(align))
	if a == 0 {
		return legacyView{}, err
	}
	return legacyView{addr: a, data: unsafe.Slice((*byte)(unsafe.Pointer(a+uintptr(align))), size)}, nil
}

func (s *vfsShm) shmMapLegacy(wrp *sqlite3_wrap.Wrapper, id, size int32, extend bool) (_ ptr_t, err error) {
	s.wrp = wrp
	if err := s.shmOpen(); err != nil {
		return 0, err
	}
	defer s.shmAcquire(&err)

	o, err := s.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, sysError{err, _IOERR_SHMSIZE}
	}
	if n := (int64(id) + 1) * int64(size); n > o {
		if !extend {
			return 0, nil
		}
		if err := osAllocate(s.File, n); err != nil {
			return 0, sysError{err, _IOERR_SHMSIZE}
		}
	}

	for int(id) >= len(s.shared) {
		v, err := mapLegacyView(s.File, int64(len(s.shared))*int64(size), size)
		if err != nil {
			return 0, err
		}
		s.views = append(s.views, v)
		s.shared = append(s.shared, v.data)
	}
	for int(id) >= len(s.shadow) {
		s.shadow = append(s.shadow, make([][_WALINDEX_PGSZ]byte, int(id)-len(s.shadow)+1)...)
	}
	for int(id) >= len(s.ptrs) {
		ptr := wrp.Xsqlite3_malloc64(int64(size))
		if ptr == 0 {
			return 0, _IOERR_NOMEM
		}
		copy(wrp.Bytes(ptr_t(ptr), _WALINDEX_PGSZ), s.shared[len(s.ptrs)][:])
		s.ptrs = append(s.ptrs, ptr_t(ptr))
	}
	return s.ptrs[id], nil
}

func (s *vfsShm) shmAcquire(errp *error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if errp != nil && *errp != nil {
		return
	}
	if len(s.ptrs) == 0 || legacyEqual(s.shadow[0][:], s.shared[0][:]) {
		return
	}
	for id, p := range s.ptrs {
		shared := legacyPage(s.shared[id][:])
		shadow := legacyPage(s.shadow[id][:])
		private := legacyPage(s.wrp.Bytes(p, _WALINDEX_PGSZ))
		for i, word := range shared {
			if shadow[i] != word {
				shadow[i] = word
				private[i] = word
			}
		}
	}
}

func (s *vfsShm) shmRelease() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.ptrs) == 0 || legacyEqual(s.shadow[0][:], s.wrp.Bytes(s.ptrs[0], _WALINDEX_HDR_SIZE)) {
		return
	}
	for id, p := range s.ptrs {
		shared := legacyPage(s.shared[id][:])
		shadow := legacyPage(s.shadow[id][:])
		private := legacyPage(s.wrp.Bytes(p, _WALINDEX_PGSZ))
		for i, word := range private {
			if shadow[i] != word {
				shadow[i] = word
				shared[i] = word
			}
		}
	}
}

func (s *vfsShm) shmBarrierLegacy() {
	s.shmAcquire(nil)
	s.shmRelease()
}

func (s *vfsShm) shmLockLegacy(offset, n int32, flags _ShmFlag) (err error) {
	if s.File == nil {
		return _IOERR_SHMLOCK
	}
	switch {
	case flags&_SHM_LOCK != 0:
		defer s.shmAcquire(&err)
	case flags&_SHM_EXCLUSIVE != 0:
		s.shmRelease()
	}
	switch {
	case flags&_SHM_UNLOCK != 0:
		return osUnlock(s.File, _SHM_BASE+uint32(offset), uint32(n))
	case flags&_SHM_SHARED != 0:
		return osReadLock(s.File, _SHM_BASE+uint32(offset), uint32(n), 0)
	case flags&_SHM_EXCLUSIVE != 0:
		return osWriteLock(s.File, _SHM_BASE+uint32(offset), uint32(n), 0)
	default:
		panic(errutil.AssertErr())
	}
}

func (s *vfsShm) shmUnmapLegacy(delete bool) {
	s.mu.Lock()
	if s.wrp != nil {
		for _, p := range s.ptrs {
			s.wrp.Xsqlite3_free(int32(p))
		}
	}
	s.ptrs = nil
	s.shadow = nil
	s.shared = nil
	s.mu.Unlock()
	for _, v := range s.views {
		windows.UnmapViewOfFile(v.addr)
	}
	s.views = nil
	s.Close()
	s.File = nil
	s.fileLock = false
	if delete {
		os.Remove(s.path)
	}
}

func legacyPage(s []byte) *[_WALINDEX_PGSZ / 4]uint32 {
	p := (*uint32)(unsafe.Pointer(unsafe.SliceData(s)))
	return (*[_WALINDEX_PGSZ / 4]uint32)(unsafe.Slice(p, _WALINDEX_PGSZ/4))
}

func legacyEqual(v1, v2 []byte) bool {
	return *(*[_WALINDEX_HDR_SIZE]byte)(v1[:]) == *(*[_WALINDEX_HDR_SIZE]byte)(v2[:])
}
