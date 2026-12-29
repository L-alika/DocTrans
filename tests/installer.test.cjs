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
    assert.match(nsis,/StrCmp \$0 "C:" invalid/);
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
