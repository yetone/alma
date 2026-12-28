#!/usr/bin/env bash
# Runs Alma's Tern perf targets (5 samples each, with allocs) on the
# desktop-native app. Pre-change baselines measured on Apple M3 Pro at
# c8c877e02 (5 runs each):
#
#   BenchmarkTernTarget_MermaidClosedCold   151.8 ms/op  38.4 MB/op  1.57M allocs/op
#   BenchmarkTernTarget_LineDiff1200          4.83 ms/op  6.92 MB/op  35,493 allocs/op
#   BenchmarkTernTarget_MathColdEvict       114.1 µs/op  62.9 KB/op   1,626 allocs/op
#   BenchmarkBaseline_D3_IgParse_PerFrame     6.07 µs/op  7,016 B/op   50 allocs/op
#
# Tern's own Rust workspace is not built here: it needs its pinned nightly
# toolchain and vendored GPU crates. We report only numbers measured in
# this repository and never claim a Tern benchmark we did not run.
set -euo pipefail
cd "$(dirname "$0")/.."

GO="${GO:-}"
if [ -z "$GO" ]; then
	if command -v go >/dev/null 2>&1; then
		GO=go
	elif [ -x /Users/bytedance/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.3.darwin-arm64/bin/go ]; then
		GO=/Users/bytedance/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.3.darwin-arm64/bin/go
	else
		echo "go not found: set GO=/path/to/go" >&2
		exit 1
	fi
fi

export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
export GOSUMDB="${GOSUMDB:-sum.golang.google.cn}"

"$GO" test ./internal/app -run '^$' \
	-bench 'BenchmarkTernTarget_|BenchmarkBaseline_D3_IgParse_PerFrame' \
	-benchmem -count "${COUNT:-5}" "$@"
