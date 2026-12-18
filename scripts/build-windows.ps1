param(
    [string]$Arch = "amd64",
    [string]$Output = "dist\WeSpeak.exe",
    [string]$Version = ""
)

$ErrorActionPreference = "Stop"

function Invoke-Checked {
    param(
        [string]$FilePath,
        [string[]]$Arguments
    )
    & $FilePath @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "Command failed with exit code ${LASTEXITCODE}: $FilePath $($Arguments -join ' ')"
    }
}

$repoRoot = Resolve-Path (Join-Path $PSScriptRoot "..")
Push-Location $repoRoot
$sysoPath = "cmd/ts3gui/rsrc_windows_$Arch.syso"
try {
    Write-Host "[1/3] Exporting 256x256 WeSpeak icon..."
    Invoke-Checked "go" @("run", "./cmd/ts3gui/winres/gen_icon.go", "cmd/ts3gui/winres/icon.png")

    $winresExe = "go-winres"
    if (-not (Get-Command $winresExe -ErrorAction SilentlyContinue)) {
        Write-Host "[2/3] Installing go-winres..."
        Invoke-Checked "go" @("install", "github.com/tc-hib/go-winres@latest")
        $gopath = (go env GOPATH).Trim()
        $candidate = Join-Path $gopath "bin\go-winres.exe"
        if (Test-Path $candidate) {
            $winresExe = $candidate
        }
    } else {
        Write-Host "[2/3] Generating Windows resource (.syso)..."
    }

    # Remove any leftover .syso files to avoid "too many .rsrc sections"
    Get-ChildItem -Path "cmd/ts3gui" -Filter "*.syso" -ErrorAction SilentlyContinue | Remove-Item -Force

    $winresArgs = @("make", "--in", "cmd/ts3gui/winres/winres.json", "--out", "cmd/ts3gui/rsrc", "--arch", $Arch)
    if ($Version) {
        $cleanVer = $Version.TrimStart("v")
        $fileVer = ($cleanVer -split "-")[0]
        $winresArgs += @("--file-version", $fileVer, "--product-version", $cleanVer)
    }
    Invoke-Checked $winresExe $winresArgs

    if (-not (Test-Path $sysoPath)) {
        throw "Expected resource file not found: $sysoPath"
    }

    $outDir = Split-Path -Parent $Output
    if ($outDir -and -not (Test-Path $outDir)) {
        New-Item -ItemType Directory -Path $outDir -Force | Out-Null
    }

    $ldflags = "-s -w"
    if ($Version) {
        $ldflags += " -X ts3client/service.BuildVersion=$Version"
    }
    try {
        $gitCommit = (git rev-parse --short HEAD 2>$null)
        if ($LASTEXITCODE -eq 0 -and $gitCommit) {
            $ldflags += " -X ts3client/service.BuildCommit=$($gitCommit.Trim())"
        }
    } catch {}

    Write-Host "[3/3] Building binary ($Output)..."
    $env:GOOS = "windows"
    $env:GOARCH = $Arch
    $env:CGO_ENABLED = "0"
    Invoke-Checked "go" @("build", "-trimpath", "-ldflags=$ldflags", "-o", $Output, "./cmd/ts3gui")

    Write-Host "Build succeeded: $Output"
} finally {
    if (Test-Path $sysoPath) {
        Remove-Item -Force $sysoPath
    }
    Pop-Location
}
