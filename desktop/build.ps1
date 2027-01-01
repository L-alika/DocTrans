param([switch]$CleanInstall, [string]$Version = '', [switch]$RequireFixedWebView2)
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    if ((go env GOOS) -ne 'windows' -or (go env GOARCH) -ne 'amd64') {
        throw 'Use a Windows x64 Go toolchain.'
    }
    if ($CleanInstall -or !(Test-Path ../frontend/node_modules/pdfjs-dist/build/pdf.worker.min.mjs) -or !(Test-Path ../frontend/node_modules/.bin/vite.cmd)) {
        npm.cmd --prefix ../frontend ci --no-audit --no-fund
        if ($LASTEXITCODE) { throw 'npm ci failed' }
    }
    npm.cmd --prefix ../frontend run build -- --outDir ../desktop/dist --emptyOutDir
    if ($LASTEXITCODE -or !(Test-Path dist/index.html)) { throw 'UI build failed' }
    go test ./internal/...
    if ($LASTEXITCODE) { throw 'Tests failed' }
    New-Item -ItemType Directory -Force out | Out-Null
    # Inject the release version and, when provided, the formal
    # license public key (never a private key). Without a public key
    # the build keeps the placeholder and licensing stays unrestricted.
    $ldflags = '-H windowsgui -s -w'
    if ($RequireFixedWebView2) { $ldflags += ' -X main.requireFixedWebView2=yes' }
    if ($Version) {
        if ($Version -notmatch '^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$') {
            throw "Version must be semantic versioning, e.g. 1.4.0 (got $Version)"
        }
        $ldflags += " -X doctrans/desktop/internal/core.AppVersion=$Version"
    }
    if ($env:DOCTRANS_LICENSE_PUBLIC_KEY) {
        $ldflags += " -X doctrans/desktop/internal/core.LicensePublicKeyB64=$($env:DOCTRANS_LICENSE_PUBLIC_KEY.Trim())"
        Write-Host 'License public key injected from DOCTRANS_LICENSE_PUBLIC_KEY.'
    } else {
        Write-Warning 'No DOCTRANS_LICENSE_PUBLIC_KEY: placeholder key build, licensing unrestricted (not for formal release).'
    }
    go build -trimpath -buildvcs=false -tags 'desktop,production,wv2runtime.error' -ldflags $ldflags -o out/DocTrans-PDF-x64.exe .
    if ($LASTEXITCODE) { throw 'Build failed' }
    Get-FileHash out/DocTrans-PDF-x64.exe
} finally {
    Pop-Location
}
