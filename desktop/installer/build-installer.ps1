# Build the DocTrans (Go edition) Windows installer.
#
#   .\build-installer.ps1 -Version 1.4.0
#   .\build-installer.ps1 -Version 1.4.0 -OcrDir D:\stage\ocr -LibreOfficeDir D:\stage\libreoffice
#
# Prerequisites: Windows x64, Go, Node/npm (frontend), NSIS 3.x
# (makensis on PATH or -Makensis <path>). Code signing is optional
# and only runs when a certificate is configured (see README.md);
# without one the installer is produced unsigned and the script
# says so plainly.
param(
    [Parameter(Mandatory = $true)][string]$Version,
    [string]$Makensis = 'makensis.exe',
    [string]$OcrDir = '',
    [string]$LibreOfficeDir = '',
    [string]$SignCertThumbprint = $env:DOCTRANS_SIGN_CERT_THUMBPRINT,
    [string]$TimestampUrl = 'http://timestamp.digicert.com'
)
$ErrorActionPreference = 'Stop'
$installerDir = $PSScriptRoot
$desktopDir = Split-Path $installerDir -Parent
$payload = Join-Path $desktopDir 'out\payload'

if ($Version -notmatch '^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$') {
    throw "Version must be semantic versioning, e.g. 1.4.0 (got $Version)"
}
if (-not (Get-Command $Makensis -ErrorAction SilentlyContinue)) {
    throw "makensis not found. Install NSIS 3.x (https://nsis.sourceforge.io/) or pass -Makensis <path>."
}

# 1. Build the program with version (and license public key, when
#    provided via environment) injected.
Push-Location $desktopDir
try {
    & .\build.ps1 -Version $Version
    if ($LASTEXITCODE) { throw 'build.ps1 failed' }
} finally { Pop-Location }

# 2. Stage the payload exactly as listed in README.md. Refuse to
#    stage user data or private keys.
if (Test-Path $payload) { Remove-Item $payload -Recurse -Force }
New-Item -ItemType Directory -Force $payload | Out-Null
Copy-Item (Join-Path $desktopDir 'out\DocTrans-PDF-x64.exe') (Join-Path $payload 'DocTrans.exe')
Copy-Item (Join-Path $desktopDir 'README.md') (Join-Path $payload 'README.md')
if ($OcrDir) {
    if (-not (Test-Path (Join-Path $OcrDir 'rapidocr_service.py'))) {
        throw "OcrDir must contain rapidocr_service.py (got $OcrDir)"
    }
    Copy-Item $OcrDir (Join-Path $payload 'ocr') -Recurse
} else {
    Write-Warning 'No -OcrDir given: installer will not include OCR components; OCR tools will prompt for them.'
}
if ($LibreOfficeDir) {
    if (-not (Test-Path (Join-Path $LibreOfficeDir 'program\soffice.exe'))) {
        throw "LibreOfficeDir must contain program\soffice.exe (got $LibreOfficeDir)"
    }
    Copy-Item $LibreOfficeDir (Join-Path $payload 'libreoffice') -Recurse
} else {
    Write-Warning 'No -LibreOfficeDir given: Office conversion will use a system LibreOffice if present.'
}
$forbidden = Get-ChildItem $payload -Recurse -File | Where-Object {
    $_.Name -match 'license-private|license\.dat$|trial\.json$|machine-id$' -or
    $_.FullName -match 'DocTrans-Go-Data'
}
if ($forbidden) { throw "Refusing to package private/user files: $($forbidden.FullName -join ', ')" }

# 3. Optional Authenticode signing of the program, then installer.
function Invoke-Sign([string]$Path) {
    if (-not $SignCertThumbprint) { return $false }
    $signtool = Get-Command signtool.exe -ErrorAction SilentlyContinue
    if (-not $signtool) { throw 'signtool.exe not found (install Windows SDK) but a signing certificate was configured.' }
    & $signtool.Source sign /sha1 $SignCertThumbprint /fd SHA256 /tr $TimestampUrl /td SHA256 $Path
    if ($LASTEXITCODE) { throw "signtool failed for $Path" }
    & $signtool.Source verify /pa $Path
    if ($LASTEXITCODE) { throw "signtool verify failed for $Path" }
    return $true
}
$signedExe = Invoke-Sign (Join-Path $payload 'DocTrans.exe')

# 4. Compile the installer.
Push-Location $installerDir
try {
    & $Makensis "/DAPP_VERSION=$Version" "/DPAYLOAD_DIR=$payload" 'DocTrans.nsi'
    if ($LASTEXITCODE) { throw 'makensis failed' }
} finally { Pop-Location }
$setup = Join-Path $installerDir "DocTrans-Setup-$Version.exe"
if (-not (Test-Path $setup)) { throw "Installer not produced: $setup" }
$signedSetup = Invoke-Sign $setup

# 5. Report artifact + checksum for the update manifest / release.
$hash = (Get-FileHash $setup -Algorithm SHA256).Hash.ToLower()
Write-Host "Installer: $setup"
Write-Host "SHA256:    $hash"
if (-not $signedExe -or -not $signedSetup) {
    Write-Warning 'UNSIGNED build (no DOCTRANS_SIGN_CERT_THUMBPRINT): Windows SmartScreen will warn users. See README.md signing section.'
}
Write-Host "Update manifest example:"
Write-Host (@{
    version = $Version
    url = "https://<release-host>/DocTrans-Setup-$Version.exe"
    sha256 = $hash
    notes = '<release notes>'
    publishedAt = (Get-Date -Format 'yyyy-MM-dd')
} | ConvertTo-Json)
