# Windows x64 local build. Requires Go and a MinGW-w64 C compiler.
[CmdletBinding()]
param(
    [switch]$Test,
    [string]$Compiler = 'gcc',
    [string]$Output = 'out/nxpress.exe'
)

$ErrorActionPreference = 'Stop'
$oldEnv = @{}
foreach ($name in @('GOOS', 'GOARCH', 'CGO_ENABLED', 'CC')) {
    $oldEnv[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}

function Invoke-Go {
    & go @args
    if ($LASTEXITCODE -ne 0) {
        throw "Go command failed (exit $LASTEXITCODE): go $args"
    }
}

Push-Location $PSScriptRoot
try {
    if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) {
        throw 'This script targets Windows x64.'
    }
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
        throw 'Install Go and add it to PATH. See go.mod for the required toolchain.'
    }
    if (-not (Get-Command $Compiler -CommandType Application -ErrorAction SilentlyContinue)) {
        throw 'Install a MinGW-w64 x64 C compiler (for example MSYS2 UCRT64 GCC), add its bin directory to PATH, or pass -Compiler.'
    }
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '1'
    $env:CC = $Compiler
    $version = 'dev-local'
    if (Get-Command git -ErrorAction SilentlyContinue) {
        $revision = & git rev-parse --short=7 HEAD 2>$null
        if ($LASTEXITCODE -eq 0 -and $revision) {
            $version = "dev-$revision"
        }
    }

    Invoke-Go run github.com/tc-hib/go-winres@v0.3.3 make --in build/winres-unofficial/winres.json --arch amd64 --file-version 0.0.0.0 --product-version $version
    if ($Test) {
        Invoke-Go vet -tags 'desktop,production' ./...
        Invoke-Go test -tags 'desktop,production' ./...
    }
    $target = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Output)
    New-Item -ItemType Directory -Force -Path (Split-Path -Parent $target) | Out-Null
    Invoke-Go build -tags 'desktop,production' -trimpath -ldflags "-s -w -X main.version=$version" -o $target .
    Write-Host "Built: $target"
}
finally {
    foreach ($name in $oldEnv.Keys) {
        [Environment]::SetEnvironmentVariable($name, $oldEnv[$name], 'Process')
    }
    Pop-Location
}
