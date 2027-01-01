const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

// Static self-check for the Go edition NSIS installer. The cloud
// build machine has no makensis, so this guards the required
// directives/structure; it does not replace compiling with NSIS
// and verifying install/upgrade/uninstall on real Windows.
const nsi = fs.readFileSync(
    path.join(__dirname, '../desktop/installer/DocTrans.nsi'), 'utf8');

test('installer is per-user, directory-selectable, with components', () => {
    assert.match(nsi, /Unicode true/);
    assert.match(nsi, /RequestExecutionLevel user/);
    assert.match(nsi, /InstallDir "\$LOCALAPPDATA\\Programs\\DocTrans"/);
    assert.match(nsi, /MUI_PAGE_DIRECTORY/);
    assert.match(nsi, /MUI_PAGE_COMPONENTS/);
    assert.match(nsi, /Section "桌面快捷方式"/);
    assert.match(nsi, /CreateShortcut "\$DESKTOP\\/);
    assert.match(nsi, /CreateShortcut "\$SMPROGRAMS\\/);
    assert.doesNotMatch(nsi, /HKLM|RequestExecutionLevel admin/);
});

test('uninstaller is registered and visible in installed apps', () => {
    assert.match(nsi, /WriteUninstaller "\$INSTDIR\\Uninstall\.exe"/);
    for (const key of ['DisplayName', 'DisplayVersion', 'Publisher',
        'InstallLocation', 'DisplayIcon', 'UninstallString', 'EstimatedSize']) {
        assert.match(nsi, new RegExp(`WriteReg(Str|DWORD) HKCU "\\$\\{APP_KEY\\}" "${key}"`), key);
    }
    assert.match(nsi, /CurrentVersion\\Uninstall\\DocTrans-Go/);
});

test('uninstall never recursively deletes data or unrecognized runtime files', () => {
    assert.match(nsi, /ReadRegStr \$0 HKCU "\$\{APP_KEY\}" "InstallLocation"/);
    assert.match(nsi, /!insertmacro RemovePayload/);
    assert.doesNotMatch(nsi, /RMDir\s+\/r|Delete\s+".*\*|taskkill|ExecWait|nsExec/i);
    assert.match(nsi, /Call CheckDestination[\s\S]*!insertmacro GuardDirectories[\s\S]*SetOverwrite on/);
    assert.match(nsi, /FindFirst[\s\S]*所选目录内已有其他文件/);
    assert.doesNotMatch(nsi, /WriteReg(Str|ExpandStr).*Environment/i);
});

test('component inclusion is required and production builds require private WebView2', () => {
    assert.match(nsi, /!include "\$\{PAYLOAD_DIR\}\\components\.nsh"/);
    assert.match(nsi, /!insertmacro InstallPayload/);
    assert.doesNotMatch(nsi, /File\s+\/nonfatal/);
    assert.match(nsi, /VIProductVersion "\$\{APP_VERSION_QUAD\}"/);
    const builder=fs.readFileSync(path.join(__dirname,'../desktop/installer/build-installer.ps1'),'utf8');
    assert.match(builder,/build\.ps1 -Version \$Version -RequireFixedWebView2/);
    assert.ok(builder.indexOf('if ($CheckOnly) { return }') < builder.indexOf('Get-Command $Makensis'));
});

test('sections and functions are balanced', () => {
    const count = re => (nsi.match(re) || []).length;
    assert.equal(count(/^Section /gm), count(/^SectionEnd/gm));
    assert.equal(count(/^Function /gm), count(/^FunctionEnd/gm));
});

test('ships the project notice and reports invalid install destinations before copying', () => {
    assert.equal(nsi.charCodeAt(0),0xFEFF,'UTF-8 BOM required for NSIS 3 defaults');
    assert.match(nsi,/AllowSkipFiles off/);
    assert.match(nsi,/!define MUI_PAGE_CUSTOMFUNCTION_LEAVE CheckDestination\s+!insertmacro MUI_PAGE_DIRECTORY/);
    assert.match(nsi,/File "\$\{PAYLOAD_DIR\}\\LICENSE\.txt"/);
    assert.match(nsi,/!insertmacro RemoveOwned "\$INSTDIR\\LICENSE\.txt"/);
    const builder=fs.readFileSync(path.join(__dirname,'../desktop/installer/build-installer.ps1'),'utf8');
    assert.match(builder,/Copy-Item -LiteralPath \(Join-Path \$repoDir 'LICENSE'\).*'LICENSE\.txt'/);
    assert.match(nsi,/VIAddVersionKey "LegalCopyright" "Copyright \(c\) 2018 Alika"/);
});

test('blocked Windows build stops before staging and NSIS stops before any includes',()=>{
    const ps=fs.readFileSync(path.join(__dirname,'../desktop/installer/build-installer.ps1'),'utf8');
    const block="if (-not $CheckOnly) { throw 'Release blocked";
    assert.ok(ps.indexOf(block)>0 && ps.indexOf(block)<ps.indexOf('& node'));
    assert.ok(nsi.startsWith('\uFEFF!error "Release blocked'));
    assert.equal(require('../desktop/installer/release-lock.json').approvedManifestSHA256,null);
});
