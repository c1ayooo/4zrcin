#!/usr/bin/env pwsh
# Thin entry: the kernel drift check against the upstream kernel.
#
# All comparison logic lives in cmd/zrcin-gate (-check-fork-drift), the same
# single implementation the gate runs as a step and scripts/check-fork-drift.sh
# calls; this script only locates the repository root and forwards arguments.
#
#   pwsh -File scripts/check-fork-drift.ps1
#   pwsh -File scripts/check-fork-drift.ps1 -upstream-dir ..\saker
#   pwsh -File scripts/check-fork-drift.ps1 -list   # registry lines for the current tree
#
# Run `pwsh -File scripts/gate.ps1 -h` for the shared options.
$ErrorActionPreference = "Stop"

$root = Split-Path -Parent $PSScriptRoot
if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    [Console]::Error.WriteLine("找不到 go：需要 Go 1.26+（winget install GoLang.Go 或 https://go.dev/dl/），装好后重开终端。")
    exit 1
}

Push-Location $root
try {
    & go run ./cmd/zrcin-gate -check-fork-drift @args
    exit $LASTEXITCODE
}
finally {
    Pop-Location
}
