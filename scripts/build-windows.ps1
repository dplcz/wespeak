param(
    [ValidateSet("amd64", "arm64")]
    [string]$Arch = "amd64",
    [string]$Output = "dist\WeSpeak.exe",
    [string]$Version = "",
    [switch]$EnableVLAN,
    [string]$WintunPath = "",
    [string]$WintunSHA256 = "",
    [string]$GoExe = "go"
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

$embedWintun = -not [string]::IsNullOrWhiteSpace($WintunPath)
if (-not $embedWintun -and -not [string]::IsNullOrWhiteSpace($WintunSHA256)) {
    throw "-WintunSHA256 requires -WintunPath."
}
$useVLAN = $EnableVLAN.IsPresent -or $embedWintun

$absWintun = ""
$wintunActualSHA = ""
if ($embedWintun) {
    if (-not (Test-Path -LiteralPath $WintunPath -PathType Leaf)) {
        throw "wintun.dll not found at '$WintunPath'. Provide an officially signed local wintun.dll; automatic download is disabled."
    }
    $absWintun = (Resolve-Path -LiteralPath $WintunPath).Path

    # Verify PE machine type matches target GOARCH (0x8664 = amd64, 0xAA64 = arm64).
    $bytes = [System.IO.File]::ReadAllBytes($absWintun)
    if ($bytes.Length -lt 0x40 -or $bytes[0] -ne 0x4D -or $bytes[1] -ne 0x5A) {
        throw "'$absWintun' is not a valid PE binary."
    }
    $peOff = [BitConverter]::ToInt32($bytes, 0x3C)
    if ($peOff -lt 0 -or ($peOff + 6) -gt $bytes.Length) {
        throw "'$absWintun' has invalid PE header offset."
    }
    $machine = [BitConverter]::ToUInt16($bytes, $peOff + 4)
    $wantMachine = if ($Arch -eq "amd64") { 0x8664 } else { 0xAA64 }
    if ($machine -ne $wantMachine) {
        throw ("wintun.dll machine mismatch: got 0x{0:X4}, want 0x{1:X4} for GOARCH={2}" -f $machine, $wantMachine, $Arch)
    }

    # Verify Authenticode signature before embedding.
    $sig = Get-AuthenticodeSignature -LiteralPath $absWintun
    if ($sig.Status -ne "Valid") {
        throw "wintun.dll Authenticode signature check failed: $($sig.Status) ($($sig.StatusMessage))"
    }

    $wintunActualSHA = (Get-FileHash -LiteralPath $absWintun -Algorithm SHA256).Hash.ToLowerInvariant()
    if (-not [string]::IsNullOrWhiteSpace($WintunSHA256)) {
        $wantSHA = ($WintunSHA256.Trim().ToLowerInvariant() -replace '^sha256:', '' -replace '[\s-]', '')
        if ($wintunActualSHA -ne $wantSHA) {
            throw "wintun.dll SHA-256 mismatch: got $wintunActualSHA, want $wantSHA"
        }
    }
    Write-Host "Verified $absWintun (arch=$Arch, sha256=$wintunActualSHA, signer=$($sig.SignerCertificate.Subject))"
}

$repoRoot = Resolve-Path (Join-Path $PSScriptRoot "..")
Push-Location $repoRoot
$sysoPath = "cmd/ts3gui/rsrc_windows_$Arch.syso"
$embedDir = Join-Path $repoRoot "internal\vlan\embedded"
$stagedDll = Join-Path $embedDir "wintun_$Arch.dll"
$createdEmbedDir = $false

try {
    Write-Host "[1/3] Exporting 256x256 WeSpeak icon..."
    Invoke-Checked $GoExe @("run", "./cmd/ts3gui/winres/gen_icon.go", "cmd/ts3gui/winres/icon.png")

    function Resolve-WinresExe {
        if (Get-Command "go-winres" -ErrorAction SilentlyContinue) {
            return "go-winres"
        }
        $gobin = (& $GoExe env GOBIN).Trim()
        if ($gobin) {
            $cand = Join-Path $gobin "go-winres.exe"
            if (Test-Path -LiteralPath $cand -PathType Leaf) { return $cand }
        }
        $gopath = (& $GoExe env GOPATH).Trim()
        if ($gopath) {
            $cand = Join-Path $gopath "bin\go-winres.exe"
            if (Test-Path -LiteralPath $cand -PathType Leaf) { return $cand }
        }
        return ""
    }

    $winresExe = Resolve-WinresExe
    if (-not $winresExe) {
        Write-Host "[2/3] Installing go-winres..."
        Invoke-Checked $GoExe @("install", "github.com/tc-hib/go-winres@latest")
        $winresExe = Resolve-WinresExe
        if (-not $winresExe) {
            throw "go-winres installed but could not be found in PATH, GOBIN, or GOPATH\bin."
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

    if ($embedWintun) {
        if (-not (Test-Path -LiteralPath $embedDir)) {
            New-Item -ItemType Directory -Path $embedDir | Out-Null
            $createdEmbedDir = $true
        }
        Copy-Item -LiteralPath $absWintun -Destination $stagedDll -Force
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
    if ($embedWintun) {
        $ldflags += " -X ts3client/internal/vlan.embeddedWintunSHA256=$wintunActualSHA"
    }

    $tags = @()
    if ($embedWintun) {
        $tags += @("experimental_vlan", "embed_wintun")
    } elseif ($useVLAN) {
        $tags += @("experimental_vlan")
    }
    $tags += @("mygo_nowebview", "mygo_noinspector")
    $buildArgs = @("build", "-trimpath", "-tags", ($tags -join ","))
    $buildArgs += @("-ldflags=$ldflags", "-o", $Output, "./cmd/ts3gui")

    Write-Host "[3/3] Building binary ($Output)..."
    $env:GOOS = "windows"
    $env:GOARCH = $Arch
    $env:CGO_ENABLED = "0"
    Invoke-Checked $GoExe $buildArgs

    Write-Host "Build succeeded: $Output"
} finally {
    if (Test-Path -LiteralPath $sysoPath) {
        Remove-Item -LiteralPath $sysoPath -Force
    }
    if (Test-Path -LiteralPath $stagedDll) {
        Remove-Item -LiteralPath $stagedDll -Force
    }
    if ($createdEmbedDir -and (Test-Path -LiteralPath $embedDir)) {
        $remaining = Get-ChildItem -LiteralPath $embedDir -Force
        if ($remaining.Count -eq 0) {
            Remove-Item -LiteralPath $embedDir -Force
        }
    }
    Pop-Location
}
