# Runs on the Windows build agent only. Nothing is installed into the host Python.
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot
$src = Join-Path $root 'embedded'
$app = Join-Path $root 'dist/win-unpacked'
$rt = Join-Path $app 'runtime'
if (!(Test-Path "$app/DocTrans.exe")) { throw 'Electron build missing' }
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

# Use the application-local redistributable CRT from the build agent's VS installation.
$crt = $env:DOCTRANS_CRT_DIR
if (!$crt) {
    $vswhere = "${env:ProgramFiles(x86)}\Microsoft Visual Studio\Installer\vswhere.exe"
    $vs = & $vswhere -latest -products '*' -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
    if (!$vs) { throw 'Visual Studio x64 C++ tools missing' }
    $crt = Get-ChildItem "$vs/VC/Redist/MSVC/*/x64/Microsoft.VC*.CRT" -Directory |
        Sort-Object FullName -Descending | Select-Object -First 1 -ExpandProperty FullName
}
if (!$crt) { throw 'Missing x64 CRT folder' }
foreach ($dll in 'msvcp140.dll','vcruntime140.dll','vcruntime140_1.dll') {
    if (!(Test-Path "$crt/$dll")) { throw "Missing CRT file: $dll" }
}
foreach ($dir in 'python','jdk/bin','poppler/Library/bin','ghostscript/bin','libreoffice/program') {
    Copy-Item "$crt/*.dll" (Join-Path $rt $dir) -Force
}
Copy-Item "$crt/*.dll" $app -Force

$py = "$rt/python/python.exe"
@('python310.zip','.','Lib\site-packages','..\..\resources\scripts','import site') |
    Set-Content "$rt/python/python310._pth" -Encoding ascii
# Resolve once for CPython 3.10 x64. Exclude unused Paddle wheels from the installer.
python -I -c 'import sys; assert sys.version_info[:2] == (3, 10) and sys.maxsize > 2**32'
if ($LASTEXITCODE) { throw 'Build Python must be 3.10 x64' }
python -I -m pip --isolated install --disable-pip-version-check --no-index --no-cache-dir --no-compile --only-binary=:all: --find-links "$root/deploy-package" --target "$rt/python/Lib/site-packages" numpy Pillow opencv-python onnxruntime rapidocr-onnxruntime pdf2image pymupdf shapely pyclipper PyYAML tqdm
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
