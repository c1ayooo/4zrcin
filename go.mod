module github.com/c1ayooo/4zrcin

go 1.26.0

require google.golang.org/protobuf v1.36.12

require (
	golang.org/x/sys v0.50.0
	gopkg.in/yaml.v3 v3.0.1
	modernc.org/sqlite v1.60.1
)

require (
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/kr/fs v0.1.0 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-strftime v1.0.0 // indirect
	github.com/pkg/sftp v1.13.11 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	modernc.org/libc v1.77.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
)

require (
	github.com/c1ayooo/4zwebshell v0.0.0-20261128131819-1e8105c9d9fa
	github.com/golang-jwt/jwt/v5 v5.3.1
	golang.org/x/crypto v0.59.0
)

// The webshell library is stdlib-only, but its module declares the engine
// modules; replace directives do not propagate, so the console carries them.
replace github.com/c1ayooo/4zwebshell => ../4zwebshell

replace (
	github.com/chainreactors/cyber => ../cyber-harness
	github.com/chainreactors/cyber/aop => ../cyber-harness/aop
)

require (
	github.com/c1ayooo/4zops v0.0.0
	github.com/chainreactors/cyber/aop v0.0.0
)

replace github.com/c1ayooo/4zops => ../4zops
