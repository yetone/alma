github.com/ncruces/go-sqlite3 v0.37.0 (tests removed), two changes:

- conn.go: Xgo_progress_handler yields every 1024th call instead of every 16th.
- vfs/shm_windows.go: on Windows 10 before 1803, where the placeholder APIs
  (VirtualAlloc2/MapViewOfFile3) used to map the WAL-index into wasm memory do
  not exist, keep a private WAL-index and sync it through MapViewOfFile, as
  v0.35 did. Without this, opening a WAL database on Windows 10 1607 fails with
  disk I/O error (#361).
