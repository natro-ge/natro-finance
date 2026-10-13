# Build for Linux and deploy to the VPS (PLAN.md section 12).
#
#   .\deploy\deploy.ps1 -Server root@203.0.113.10
#
# Runs the tests first; the server keeps the previous binary as finance.prev
# for a quick rollback:  ssh root@SERVER "mv /opt/finance/finance.prev /opt/finance/finance && systemctl restart finance"
param(
    [Parameter(Mandatory = $true)][string]$Server,
    [switch]$SkipTests
)
$ErrorActionPreference = "Stop"
Set-Location (Split-Path $PSScriptRoot -Parent)

if (-not $SkipTests) {
    go test ./...
    if ($LASTEXITCODE -ne 0) { throw "tests failed; not deploying" }
}

$env:GOOS = "linux"; $env:GOARCH = "amd64"; $env:CGO_ENABLED = "0"
try {
    go build -trimpath -ldflags "-s -w" -o dist/finance ./cmd/server
    if ($LASTEXITCODE -ne 0) { throw "build failed" }
} finally {
    Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED
}

scp dist/finance "${Server}:/opt/finance/finance.new"
if ($LASTEXITCODE -ne 0) { throw "upload failed" }
ssh $Server @'
set -e
cd /opt/finance
[ -f finance ] && cp finance finance.prev
chmod 755 finance.new && mv finance.new finance
systemctl restart finance
sleep 2
systemctl is-active --quiet finance && echo "finance is running" || { journalctl -u finance -n 30 --no-pager; exit 1; }
'@
if ($LASTEXITCODE -ne 0) { throw "restart failed (see log above)" }
Write-Host "Deployed to $Server"
