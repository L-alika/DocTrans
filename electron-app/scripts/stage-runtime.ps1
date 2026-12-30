# Runs on the Windows build agent only. Nothing is installed into the host Python.
param([switch]$Resume, [switch]$BuildSetup)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot
$src = Join-Path $root 'embedded'
$app = Join-Path $root 'dist/win-unpacked'
$rt = Join-Path $app 'runtime'
if (!(Test-Path "$app/DocTrans.exe")) { throw 'Electron build missing' }
if (!$Resume) {
    if (Test-Path $rt) { throw 'Expected a fresh win-unpacked directory' }
    New-Item -ItemType Directory -Path $rt | Out-Null

    function Expand-PortableZip($archive, $folder, $prefix) {
        $target = Join-Path $rt $folder
        if (!$prefix) {
            Expand-Archive -LiteralPath "$src/$archive" -DestinationPath $target
            return
        }
        Expand-Archive -LiteralPath "$src/$archive" -DestinationPath "$rt/extract"
        $dirs = @(Get-ChildItem "$rt/extract" -Directory -Filter $prefix)
        if ($dirs.Count -ne 1) { throw "Unexpected layout of $archive" }
        Move-Item -LiteralPath $dirs[0].FullName -Destination $target
        Remove-Item "$rt/extract" -Recurse -Force
    }
    Expand-PortableZip '01_jdk-11.0.30.7-hotspot.zip' 'jdk' 'jdk-*'
    Expand-PortableZip '02_python-3.10.9-embed-amd64.zip' 'python' ''
    Expand-PortableZip '04_Release-25.12.0-0.zip' 'poppler' 'poppler-*'
    Copy-Item "$src/ghostscript-portable" "$rt/ghostscript" -Recurse

    # Administrative extraction happens here, never on the user's machine.
    $msi = Join-Path $src '05_LibreOffice_26.2.1_Win_x86-64.msi'
    $office = Join-Path $rt 'libreoffice'
    $proc = Start-Process msiexec.exe -Wait -PassThru -ArgumentList ('/a "{0}" TARGETDIR="{1}" /qn /norestart' -f $msi,$office)
    if ($proc.ExitCode -ne 0) { throw "LibreOffice extraction failed: $($proc.ExitCode)" }
    Get-ChildItem $office -Filter '*.msi' -File | Remove-Item

} else {
    foreach ($file in 'python/python.exe','jdk/bin/java.exe','poppler/Library/bin/pdftoppm.exe','ghostscript/bin/gswin64c.exe','libreoffice/program/soffice.exe') {
        if (!(Test-Path "$rt/$file" -PathType Leaf)) { throw "Incomplete runtime: $file. Run npm run build:win" }
    }
    Write-Host '[resume] Reusing extracted runtime'
}

# The pinned Temurin x64 archive includes all three redistributable DLLs.
$crt = $env:DOCTRANS_CRT_DIR
if (!$crt) { $crt = "$rt/jdk/bin" }
$crtFiles = @('msvcp140.dll','vcruntime140.dll','vcruntime140_1.dll')
foreach ($dll in $crtFiles) {
    if (!(Test-Path "$crt/$dll" -PathType Leaf)) { throw "Missing CRT file: $crt/$dll" }
}
foreach ($dir in @($app,"$rt/python","$rt/jdk/bin","$rt/poppler/Library/bin","$rt/ghostscript/bin","$rt/libreoffice/program")) {
    foreach ($dll in $crtFiles) {
        if (!(Test-Path "$dir/$dll")) { Copy-Item -LiteralPath "$crt/$dll" -Destination $dir }
    }
}

$py = "$rt/python/python.exe"
@('python310.zip','.','Lib\site-packages','..\..\resources\scripts','import site') |
    Set-Content "$rt/python/python310._pth" -Encoding ascii
# Resolve once for CPython 3.10 x64. Exclude unused Paddle wheels from the installer.
$pip = "$src/tools/pip-25.3-py3-none-any.whl"
$hash = '9655943313a94722b7774661c21049070f6bbb0a1516bf02f7c8d5d9201514cd'
if (!(Test-Path $pip) -or (Get-FileHash $pip -Algorithm SHA256).Hash -ne $hash) {
    New-Item -ItemType Directory -Force "$src/tools" | Out-Null
    $url = 'https://files.pythonhosted.org/packages/44/3c/d717024885424591d5376220b5e836c2d5293ce2011523c9de23ff7bf068/pip-25.3-py3-none-any.whl'
    curl.exe -q -fL --retry 4 --connect-timeout 25 --progress-bar -o "$pip.part" $url
    if ($LASTEXITCODE -or (Get-FileHash "$pip.part" -Algorithm SHA256).Hash -ne $hash) { throw 'pip wheel download or SHA256 verification failed' }
    Move-Item "$pip.part" $pip -Force
}
# Run pip directly from the verified wheel with embedded Python, never install it globally.
& $py -B -I -c 'import sys; sys.path.insert(0,sys.argv.pop(1)); from pip._internal.cli.main import main; sys.exit(main())' $pip --isolated install --upgrade --disable-pip-version-check --no-index --no-cache-dir --no-compile --only-binary=:all: --find-links "$root/deploy-package" --target "$rt/python/Lib/site-packages" numpy Pillow opencv-python onnxruntime rapidocr-onnxruntime pdf2image pymupdf shapely pyclipper PyYAML tqdm
if ($LASTEXITCODE -ne 0) { throw 'Python offline resolution failed' }
$originalPath = $env:PATH
try {
    $env:PATH = "$rt/python;$env:SystemRoot\System32;$env:SystemRoot"
    & $py -B -c 'import rapidocr_onnxruntime, fitz, pdf2image, cv2, onnxruntime, PIL, yaml, shapely, pyclipper, tqdm, rapidocr_wrapper'
    if ($LASTEXITCODE -ne 0) { throw 'Embedded Python import test failed' }
    & "$rt/jdk/bin/java.exe" -version
    if ($LASTEXITCODE -ne 0) { throw 'Embedded Java failed' }
    & $py -B "$app/resources/scripts/rapidocr_wrapper.py" --test
    if ($LASTEXITCODE -ne 0) { throw 'RapidOCR model initialization failed' }
} finally {
    $env:PATH = $originalPath
}

if ($BuildSetup) {
    Push-Location $root
    try {
        node scripts/build-setup.js
        if ($LASTEXITCODE) { throw 'NSIS build failed' }
    } finally { Pop-Location }
}
