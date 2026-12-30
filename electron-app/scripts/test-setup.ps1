# Disposable Windows CI runner only. Never use an existing user installation.
param([Parameter(Mandatory)][string]$Setup)
$ErrorActionPreference = 'Stop'
if ($env:GITHUB_ACTIONS -ne 'true' -or $env:RUNNER_ENVIRONMENT -ne 'github-hosted') {
    throw 'Use a fresh GitHub-hosted runner'
}
$key = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\DocTrans'
if (Test-Path $key) { throw 'Unexpected existing install' }
function Read-EnvironmentSnapshot {
    foreach ($scope in 'Machine','User') {
        foreach ($name in 'Path','JAVA_HOME','PYTHONHOME','PYTHONPATH','JAVA_TOOL_OPTIONS') {
            "$scope/$name=" + [Environment]::GetEnvironmentVariable($name,$scope)
        }
    }
}
function Invoke-SetupTest($exe, $arguments) {
    $proc = Start-Process -FilePath $exe -ArgumentList $arguments -Wait -PassThru
    return $proc.ExitCode
}
$before = Read-EnvironmentSnapshot
$folder = 'DocTrans-Smoke-' + [guid]::NewGuid().ToString('N')
$blocked = "C:\$folder"
if ((Invoke-SetupTest $Setup "/S /D=$blocked") -eq 0 -or (Test-Path $blocked)) {
    throw 'C drive must be rejected'
}
$drive = Get-PSDrive -PSProvider FileSystem | Where-Object { $_.Name -match '^[D-Z]$' -and $_.Free -gt 8GB } | Select-Object -First 1
if (!$drive) { throw 'No secondary drive with sufficient space' }
$parent = Join-Path $drive.Root "$folder 测试\Tools"
New-Item -ItemType Directory -Path $parent -Force | Out-Null
$neighbor = Join-Path $parent 'other-app.txt'
Set-Content $neighbor 'preserve'
$target = Join-Path $parent 'DocTrans'
if ((Invoke-SetupTest $Setup "/S /D=$target") -ne 0) { throw 'Offline install failed' }
$entry = Get-ItemProperty $key
if ($entry.InstallLocation -ne $target) { throw 'Wrong location' }
if ($entry.DisplayName -ne 'DocTrans 档通' -or $entry.UninstallString -ne ('"{0}\Uninstall.exe"' -f $target)) {
    throw 'Missing or invalid Windows uninstall entry'
}
if ($entry.EstimatedSize -le 0 -or !$entry.DisplayVersion) { throw 'Missing application metadata' }
$link = Join-Path ([Environment]::GetFolderPath('Programs')) '卸载 DocTrans 档通.lnk'
if (!(Test-Path -LiteralPath $link)) { throw 'Missing uninstall shortcut' }
foreach ($file in 'DocTrans.exe','Uninstall.exe','runtime/python/python.exe','runtime/libreoffice/program/soffice.exe','resources/doctrans-admin.jar') {
    if (!(Test-Path "$target/$file")) { throw "Missing $file" }
}
& "$target/runtime/jdk/bin/java.exe" -version
if ($LASTEXITCODE) { throw 'Java failed' }
& "$target/runtime/python/python.exe" -B -c 'import rapidocr_wrapper, rapidocr_onnxruntime, fitz, cv2, pdf2image'
if ($LASTEXITCODE) { throw 'Embedded Python failed' }
if (Compare-Object $before (Read-EnvironmentSnapshot)) { throw 'Installer changed environment' }
Set-Content "$target/data/output/keep.txt" 'preserve'
Set-Content "$target/keep.txt" 'preserve'
if ((Invoke-SetupTest "$target/Uninstall.exe" "/S _?=$target") -ne 0) { throw 'Uninstall failed' }
if ((Test-Path $key) -or (Test-Path "$target/DocTrans.exe") -or (Test-Path "$target/runtime/python/python.exe")) { throw 'Uninstall incomplete' }
if (!(Test-Path "$target/data/output/keep.txt") -or !(Test-Path "$target/keep.txt")) { throw 'User files removed' }
if (Compare-Object $before (Read-EnvironmentSnapshot)) { throw 'Uninstaller changed environment' }
if ((Get-Content $neighbor) -ne 'preserve') { throw 'Sibling file changed' }
if (Test-Path -LiteralPath $link) { throw 'Uninstall shortcut was not removed' }
