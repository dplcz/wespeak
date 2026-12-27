<#
.SYNOPSIS
Builds the experimental Windows desktop GUI binary with an embedded, officially signed wintun.dll.

.DESCRIPTION
Copies a local wintun.dll into the gitignored internal/vlan/embedded/ directory for build-time go:embed,
verifies its PE architecture and Authenticode signature, pins its SHA-256 via -ldflags, builds with
CGO_ENABLED=0 and -tags "experimental_vlan,embed_wintun,mygo_nowebview,mygo_noinspector", and removes the staged copy afterwards.
Does NOT download wintun.dll and does NOT commit any binary into Git.
#>
param(
    [string]$WintunPath = "wintun.dll",
    [ValidateSet("amd64", "arm64")]
    [string]$Arch = "amd64",
    [string]$Output = "ts3gui-vlan.exe",
    [string]$GoExe = "D:\GO1.27\go1.27.5\bin\go.exe"
)

$ErrorActionPreference = "Stop"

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

$sha = (Get-FileHash -LiteralPath $absWintun -Algorithm SHA256).Hash.ToLowerInvariant()
Write-Host "Verified $absWintun (arch=$Arch, sha256=$sha, signer=$($sig.SignerCertificate.Subject))"

$embedDir = Join-Path $PSScriptRoot "..\internal\vlan\embedded"
$stagedDll = Join-Path $embedDir "wintun_$Arch.dll"
$createdDir = $false

try {
    if (-not (Test-Path -LiteralPath $embedDir)) {
        New-Item -ItemType Directory -Path $embedDir | Out-Null
        $createdDir = $true
    }
    Copy-Item -LiteralPath $absWintun -Destination $stagedDll -Force

    $env:CGO_ENABLED = "0"
    $env:GO111MODULE = "on"
    $env:GOOS = "windows"
    $env:GOARCH = $Arch
    if (Test-Path -LiteralPath "D:\GO1.27\go1.27.5") {
        $env:GOROOT = "D:\GO1.27\go1.27.5"
    }
    if (-not (Test-Path -LiteralPath $GoExe -PathType Leaf)) {
        $GoExe = "go"
    }

    $ldflags = "-H windowsgui -X ts3client/internal/vlan.embeddedWintunSHA256=$sha"
    & $GoExe build -tags "experimental_vlan,embed_wintun,mygo_nowebview,mygo_noinspector" -ldflags $ldflags -o $Output ./cmd/ts3gui
    if ($LASTEXITCODE -ne 0) {
        throw "go build failed with exit code $LASTEXITCODE"
    }
    Write-Host "Built $Output with embedded wintun.dll (SHA-256 pinned: $sha)"
} finally {
    if (Test-Path -LiteralPath $stagedDll) {
        Remove-Item -LiteralPath $stagedDll -Force
    }
    if ($createdDir -and (Test-Path -LiteralPath $embedDir)) {
        $remaining = Get-ChildItem -LiteralPath $embedDir -Force
        if ($remaining.Count -eq 0) {
            Remove-Item -LiteralPath $embedDir -Force
        }
    }
}
