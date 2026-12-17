param(
    [string]$Arch = "amd64",
    [string]$Output = "WeSpeak.exe"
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

    Invoke-Checked $winresExe @("make", "--in", "cmd/ts3gui/winres/winres.json", "--out", "cmd/ts3gui/rsrc", "--arch", $Arch)

    $sysoPath = "cmd/ts3gui/rsrc_windows_$Arch.syso"
    if (-not (Test-Path $sysoPath)) {
        throw "Expected resource file not found: $sysoPath"
    }

    Write-Host "[3/3] Building GUI binary ($Output) without console window..."
    $env:GOOS = "windows"
    $env:GOARCH = $Arch
    Invoke-Checked "go" @("build", "-trimpath", "-ldflags=-H=windowsgui", "-o", $Output, "./cmd/ts3gui")

    Write-Host "Build succeeded: $Output (embedded $sysoPath)"
} finally {
    Pop-Location
}
