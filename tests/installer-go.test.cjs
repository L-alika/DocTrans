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

test('uninstall keeps user data unless explicitly confirmed', () => {
    assert.match(nsi, /IfSilent keepData/);
    assert.match(nsi, /MB_DEFBUTTON2/);
    // Data dir removal only in the deleteData branch.
    const deleteAt = nsi.indexOf('RMDir /r "$INSTDIR\\${DATA_DIR_NAME}"');
    assert.ok(deleteAt > nsi.indexOf('deleteData:'), 'data deletion must be opt-in');
    assert.ok(deleteAt < nsi.indexOf('keepData:'), 'data deletion must be opt-in');
    // Registered-location guard before deleting anything.
    assert.match(nsi, /ReadRegStr \$0 HKCU "\$\{APP_KEY\}" "InstallLocation"/);
    assert.doesNotMatch(nsi, /taskkill|ExecWait|nsExec/i);
});

test('payload manifest and version are parameterized', () => {
    assert.match(nsi, /!ifndef APP_VERSION/);
    assert.match(nsi, /!ifndef PAYLOAD_DIR/);
    assert.match(nsi, /OutFile "DocTrans-Setup-\$\{APP_VERSION\}\.exe"/);
    assert.match(nsi, /File "\$\{PAYLOAD_DIR\}\\DocTrans\.exe"/);
    assert.match(nsi, /File \/nonfatal \/r "\$\{PAYLOAD_DIR\}\\ocr\\\*\.\*"/);
    assert.match(nsi, /File \/nonfatal \/r "\$\{PAYLOAD_DIR\}\\libreoffice\\\*\.\*"/);
});

test('sections and functions are balanced', () => {
    const count = re => (nsi.match(re) || []).length;
    assert.equal(count(/^Section /gm), count(/^SectionEnd/gm));
    assert.equal(count(/^Function /gm), count(/^FunctionEnd/gm));
});
