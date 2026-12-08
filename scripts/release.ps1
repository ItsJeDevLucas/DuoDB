# Builds every duodb-server exe and, with -Upload, puts them on a GitHub release.
# Run from the duodb folder:  .\scripts\release.ps1 -Version 0.3.0 -Upload -Notes ..\server-v0.3.0.md
param(
  [Parameter(Mandatory)] [string] $Version,
  [switch] $Upload,
  [string] $Notes = ""
)
$ErrorActionPreference = "Stop"
$targets = "windows/amd64", "windows/arm64", "linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"

Remove-Item -Recurse -Force dist -ErrorAction SilentlyContinue
New-Item -ItemType Directory dist | Out-Null
$env:CGO_ENABLED = "0"
foreach ($t in $targets) {
  $os, $arch = $t.Split("/")
  $ext = if ($os -eq "windows") { ".exe" } else { "" }
  $env:GOOS = $os; $env:GOARCH = $arch
  Write-Host "building duodb-server-$os-$arch$ext"
  go build -trimpath -ldflags "-s -w -X main.version=$Version" -o "dist/duodb-server-$os-$arch$ext" ./cmd/duodb-server
  if ($LASTEXITCODE -ne 0) { throw "build failed for $t" }
}
Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED
Copy-Item dist/duodb-server-windows-amd64.exe dist/duodb-server.exe
Write-Host "`nDone, the files are in .\dist"

if ($Upload) {
  $ghArgs = @("release", "create", "v$Version", "--title", "DuoDB server v$Version")
  if ($Notes) { $ghArgs += @("--notes-file", $Notes) } else { $ghArgs += @("--notes", "") }
  $ghArgs += (Get-ChildItem dist).FullName
  gh @args
  if ($LASTEXITCODE -ne 0) { throw "upload failed" }
}
