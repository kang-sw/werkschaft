module github.com/kang-sw/devenv

go 1.23.0
toolchain go1.23.12

require (
	github.com/alecthomas/chroma/v2 v2.24.1
	github.com/benhoyt/goawk v1.34.0
	github.com/dop251/goja v0.0.0-20260603125802-cfe4039cb6d7
	github.com/evanw/esbuild v0.28.2
	github.com/gofrs/flock v0.12.1
	github.com/golang-jwt/jwt/v5 v5.3.1
	github.com/google/uuid v1.6.0
	github.com/itchyny/gojq v0.12.17
	github.com/klauspost/compress v1.18.4
	github.com/odvcencio/gotreesitter v0.59.0
	github.com/odvcencio/gotreesitter/grammars/wsruntime v0.0.0
	github.com/yuin/goldmark v1.8.7
	golang.org/x/crypto v0.35.0
	golang.org/x/net v0.35.0
	golang.org/x/sys v0.33.0
	golang.org/x/text v0.22.0
	modernc.org/sqlite v1.30.2
	mvdan.cc/sh/v3 v3.12.0
)

require (
	github.com/dlclark/regexp2 v1.12.0 // indirect
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/go-sourcemap/sourcemap v2.1.3+incompatible // indirect
	github.com/google/pprof v0.0.0-20240409012703-83162a5b38cd // indirect
	github.com/hashicorp/golang-lru/v2 v2.0.7 // indirect
	github.com/itchyny/timefmt-go v0.1.6 // indirect
	github.com/mattn/go-isatty v0.0.20 // indirect
	github.com/ncruces/go-strftime v0.1.9 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	golang.org/x/term v0.32.0 // indirect
	modernc.org/gc/v3 v3.0.0-20240107210532-573471604cb6 // indirect
	modernc.org/libc v1.52.1 // indirect
	modernc.org/mathutil v1.6.0 // indirect
	modernc.org/memory v1.8.0 // indirect
	modernc.org/strutil v1.2.0 // indirect
	modernc.org/token v1.1.0 // indirect
)

// The selected MIT subset of gotreesitter's grammars/runtime package, generated
// by scripts/grammarpack; see third_party/gotreesitter-runtime/PROVENANCE.
replace github.com/odvcencio/gotreesitter/grammars/wsruntime => ./third_party/gotreesitter-runtime
