# Builds only the native Go client; portable core binaries remain external.
param([string]$Version = '4.6.19', [string]$RsrcPath = '', [switch]$Test)
$ErrorActionPreference = 'Stop'
$root = $PSScriptRoot
Push-Location $root
try {
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    & go version
    if ($LASTEXITCODE -ne 0) { throw 'Go 1.26.3 or compatible toolchain required' }
    if (-not $RsrcPath) {
        $tool = Get-Command rsrc.exe -ErrorAction SilentlyContinue
        if ($tool) { $RsrcPath = $tool.Source }
    }
    if (-not $RsrcPath -or -not (Test-Path $RsrcPath)) { throw 'Provide rsrc.exe using -RsrcPath; see upstream pack.ps1' }
    & $RsrcPath -manifest app.manifest -ico logo.ico -arch amd64 -o rsrc_windows_amd64.syso
    if ($LASTEXITCODE -ne 0) { throw 'Manifest embedding failed' }
    if ($Test) {
        & go test -mod=readonly ./...
        if ($LASTEXITCODE -ne 0) { throw 'Tests failed' }
    }
    New-Item -ItemType Directory -Force -Path 'dist/build' | Out-Null
    $stamp = Get-Date -Format yyyyMMddHHmmss
    & go build -mod=readonly -trimpath -ldflags "-s -w -H windowsgui -X main.version=$Version -X main.windowsGUIBuild=1 -X main.buildStamp=$stamp" -o dist/build/xehn.exe .
    if ($LASTEXITCODE -ne 0) { throw 'Build failed' }
} finally { Pop-Location }
