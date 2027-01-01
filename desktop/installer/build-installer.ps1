# Go/Wails packaging. For a read-only preflight use -CheckOnly; see README.md.
param(
    [Parameter(Mandatory = $true)][string]$Version,
    [string]$Makensis = 'makensis.exe',
    [string]$OcrDir = '',
    [string]$LibreOfficeDir = '',
    [string]$WebView2Dir = '',
    [string]$NoticesDir = '',
    [switch]$CheckOnly,
    [string]$SignCertThumbprint = $env:DOCTRANS_SIGN_CERT_THUMBPRINT,
    [string]$TimestampUrl = 'http://timestamp.digicert.com'
)
$ErrorActionPreference = 'Stop'
if (-not $CheckOnly) { throw 'Release blocked pending Windows ownership, upgrade recovery and offline acceptance' }
$installerDir = $PSScriptRoot
$desktopDir = Split-Path $installerDir -Parent
$repoDir = Split-Path $desktopDir -Parent
$wrapperDir = Join-Path $repoDir 'docs\third-party\pdf-render'
if (-not (Test-Path -LiteralPath (Join-Path $repoDir 'LICENSE') -PathType Leaf)) {
    throw 'The project LICENSE must be present to build a distributable payload.'
}
if ($Version -notmatch '^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z]+([.-][0-9A-Za-z]+)*)?$') {
    throw 'Version must be a semantic version, e.g. 1.4.0 or 1.4.0-rc.1'
}
$parts = ($Version.Split('-')[0]).Split('.')
foreach ($part in $parts) {
    if ($part.Length -gt 5 -or [int]$part -gt 65535) { throw 'Windows version number segments must be <= 65535' }
}
$versionQuad = ($parts -join '.') + '.0'
foreach ($key in 'OcrDir','LibreOfficeDir','WebView2Dir','NoticesDir') {
    $value = Get-Variable -Name $key -ValueOnly
    if (-not $value -or -not (Test-Path -LiteralPath $value -PathType Container)) {
        throw "Missing -$key : offline releases require all private components and verified notices; no system fallback."
    }
}
$componentArgs = @($OcrDir, $LibreOfficeDir, $WebView2Dir, $NoticesDir, $wrapperDir)
$payloadTool = Join-Path $installerDir 'payload.cjs'
& node $payloadTool check @componentArgs
if ($LASTEXITCODE) { throw 'Offline payload preflight failed. Nothing was installed or built.' }
if ($CheckOnly) { return }
if ([string]::IsNullOrWhiteSpace($env:DOCTRANS_LICENSE_PUBLIC_KEY)) { throw 'A formal release requires DOCTRANS_LICENSE_PUBLIC_KEY (public key only).' }

$target = Join-Path $installerDir "DocTrans-Setup-$Version.exe"
if (Test-Path -LiteralPath $target) { throw "Installer already exists; move it aside before rebuilding: $target" }
if (-not (Get-Command $Makensis -ErrorAction SilentlyContinue)) {
    throw "makensis not found. Install NSIS 3.x (https://nsis.sourceforge.io/) or pass -Makensis <path>."
}

# 1. Build the program with version (and license public key, when
#    provided via environment) injected.
Push-Location $desktopDir
try {
    & .\build.ps1 -Version $Version -RequireFixedWebView2
    if ($LASTEXITCODE) { throw 'build.ps1 failed' }
} finally { Pop-Location }

# A unique workspace per invocation; never empty a caller's old payload directory.
$stage = Join-Path (Join-Path $desktopDir 'out') ('installer-' + [guid]::NewGuid().ToString('N'))
$null = New-Item -ItemType Directory -Path $stage -ErrorAction Stop
try {
    $payload = Join-Path $stage 'payload'
    & node $payloadTool stage @componentArgs $payload
    if ($LASTEXITCODE) { throw 'Staging verified offline components failed.' }
    Copy-Item -LiteralPath (Join-Path $desktopDir 'out\DocTrans-PDF-x64.exe') -Destination (Join-Path $payload 'DocTrans.exe')
    Copy-Item -LiteralPath (Join-Path $desktopDir 'README.md') -Destination (Join-Path $payload 'README.md')

    Copy-Item -LiteralPath (Join-Path $repoDir 'LICENSE') -Destination (Join-Path $payload 'LICENSE.txt')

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
        & $Makensis "/DAPP_VERSION=$Version" "/DAPP_VERSION_QUAD=$versionQuad" "/DPAYLOAD_DIR=$payload" "/DSETUP_OUT=$stage\setup.exe" 'DocTrans.nsi'
        if ($LASTEXITCODE) { throw 'makensis failed' }
    } finally { Pop-Location }
    $setup = Join-Path $stage 'setup.exe'
    if (-not (Test-Path $setup)) { throw "Installer not produced: $setup" }
    $signedSetup = Invoke-Sign $setup
    [IO.File]::Move($setup,$target) # Do not overwrite an existing artifact.
    $setup = $target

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
} finally {
    # This is an exclusive, locally created build workspace, not an install location.
    Remove-Item -LiteralPath $stage -Recurse -Force
}
