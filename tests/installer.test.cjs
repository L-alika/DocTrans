const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const {manifest} = require('../electron-app/scripts/build-setup');
const nsis = fs.readFileSync(path.join(__dirname,'../electron-app/installer.nsh'),'utf8');

test('installer never runs system installers, edits environment or kills processes', () => {
    assert.match(nsis,/RequestExecutionLevel user/);
    assert.doesNotMatch(nsis,/\b(?:ExecWait|ExecShell|nsExec|taskkill|setx|HKLM|Environment|msiexec|VC_redist)\b/i);
    assert.match(nsis,/StrCmp \$0 "C:" systemdrive/);
    assert.match(nsis,/Section "安装"\s+Call ValidateLocation/);
    assert.match(nsis,/WriteUninstaller "\$INSTDIR\\Uninstall.exe"/);
    assert.doesNotMatch(nsis,/RMDir\s+\/r/i);
});

test('uninstaller only removes shipped files, escaping NSIS variables', t => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'doctrans-'));
    t.after(()=>fs.rmSync(dir,{recursive:true,force:true}));
    fs.mkdirSync(path.join(dir,'runtime'));
    fs.writeFileSync(path.join(dir,'runtime','中文 $0.dll'),'test');
    assert.equal(manifest(dir), 'Delete "$INSTDIR\\runtime\\中文 $$0.dll"\r\nRMDir "$INSTDIR\\runtime"');
    fs.mkdirSync(path.join(dir,'Data'));
    assert.throws(()=>manifest(dir), /Unexpected packaged path/);
});

test('directory policy rejects links in the build payload', {skip:process.platform==='win32'}, t=>{
    const dir=fs.mkdtempSync(path.join(os.tmpdir(),'doctrans-'));
    t.after(()=>fs.rmSync(dir,{recursive:true,force:true}));
    fs.symlinkSync(os.tmpdir(),path.join(dir,'link'));
    assert.throws(()=>manifest(dir),/Unexpected packaged path/);
});

test('packaging counts only files and refuses personal data in portable builds', t => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'portable-'));
    t.after(() => fs.rmSync(dir, {recursive:true, force:true}));
    fs.mkdirSync(path.join(dir, 'runtime'));
    fs.writeFileSync(path.join(dir, 'runtime', 'x.dll'), 'test');
    const stats = {files:0};
    manifest(dir, stats);
    assert.equal(stats.files, 1);
    fs.mkdirSync(path.join(dir, 'data'));
    assert.throws(() => manifest(dir), /Unexpected packaged path/);
});

test('release remains LZMA and all packaging modes have distinct commands', async () => {
    assert.match(nsis, /!ifdef FAST\s+SetCompressor \/FINAL zlib\s+!else\s+SetCompressor \/FINAL lzma/);
    const {scripts} = require('../electron-app/package.json');
    for (const mode of ['portable','fast','release']) {
        assert.equal(scripts['pack:' + mode], 'node scripts/build-setup.js ' + mode);
    }
    await assert.rejects(require('../electron-app/scripts/build-setup').build('typo'), /Expected/);
});

test('new nested install path and resizable native folder picker', () => {
    assert.match(nsis, /ManifestDPIAware true/);
    assert.match(nsis, /Page custom ShowLocation LeaveLocation/);
    assert.match(nsis, /FOS_PICKFOLDERS/);
    assert.match(nsis, /\$2 != "DocTrans"/);
    assert.match(nsis, /GetFullPathNameW[\s\S]*CreateDirectory "\$INSTDIR"/);
    assert.doesNotMatch(nsis, /GetFullPathName \$INSTDIR/);
    assert.match(nsis, /StrCmp \$INSTDIR "\$0" invalid/);
    assert.match(nsis, /GetTempFileName \$2 "\$INSTDIR"/);
});

test('Windows uninstall entry is verified and the Start menu shortcut is removed', () => {
    assert.ok(nsis.includes('WriteRegStr HKCU "${APPKEY}" "DisplayName" "DocTrans 档通"'));
    assert.ok(nsis.includes('ReadRegStr $0 HKCU "${APPKEY}" "UninstallString"'));
    assert.ok(nsis.includes('CreateShortcut "$SMPROGRAMS\\卸载 DocTrans 档通.lnk" "$INSTDIR\\Uninstall.exe"'));
    assert.ok(nsis.includes('Delete "$SMPROGRAMS\\卸载 DocTrans 档通.lnk"'));
    assert.ok(nsis.includes('DeleteRegKey HKCU "${APPKEY}"'));
});
