param([switch]$CleanInstall)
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
    go build -trimpath -buildvcs=false -tags 'desktop,production,wv2runtime.error' -ldflags '-H windowsgui -s -w' -o out/DocTrans-PDF-x64.exe .
    if ($LASTEXITCODE) { throw 'Build failed' }
    Get-FileHash out/DocTrans-PDF-x64.exe
} finally {
    Pop-Location
}
