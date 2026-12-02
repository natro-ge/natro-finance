# Build the Android app's release and publish it on the server, where paired
# phones find it (Settings -> App version, and a daily check that notifies).
#
#   .\deploy\deploy-app.ps1 -Server root@203.0.113.10
#
# Raise versionCode in android/app/build.gradle.kts first: phones only take a
# higher one. The APK must be signed with the release key (keystore.properties),
# or Android refuses it as an update.
param(
    [Parameter(Mandatory = $true)][string]$Server
)
$ErrorActionPreference = "Stop"
$root = Split-Path $PSScriptRoot -Parent

Push-Location (Join-Path $root "android")
try {
    .\gradlew.bat -q assembleRelease
    if ($LASTEXITCODE -ne 0) { throw "app build failed" }
} finally {
    Pop-Location
}
$out = Join-Path $root "android/app/build/outputs/apk/release"
$meta = Get-Content (Join-Path $out "output-metadata.json") -Raw | ConvertFrom-Json
$version = $meta.elements[0].versionName
$code = $meta.elements[0].versionCode

# Upload beside the live files, then swap: the APK first, the version last,
# so a phone never sees a version whose APK isn't there yet.
ssh $Server "install -d -o finance -g finance -m 750 /var/lib/finance/app"
if ($LASTEXITCODE -ne 0) { throw "can't prepare /var/lib/finance/app" }
scp (Join-Path $out "app-release.apk") "${Server}:/var/lib/finance/app/finance.apk.new"
if ($LASTEXITCODE -ne 0) { throw "upload failed" }
scp (Join-Path $out "output-metadata.json") "${Server}:/var/lib/finance/app/output-metadata.json.new"
if ($LASTEXITCODE -ne 0) { throw "upload failed" }
ssh $Server @'
set -e
cd /var/lib/finance/app
chown finance:finance finance.apk.new output-metadata.json.new
chmod 640 finance.apk.new output-metadata.json.new
mv finance.apk.new finance.apk
mv output-metadata.json.new output-metadata.json
'@
if ($LASTEXITCODE -ne 0) { throw "publish failed" }
Write-Host "Published app $version ($code) on $Server"
