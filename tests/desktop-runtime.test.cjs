const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const os = require('node:os');
const runtime = require('../electron-app/src/desktop-runtime.cjs');

function fixture(t) {
    const root = fs.mkdtempSync(path.join(os.tmpdir(),'档通 test-'));
    t.after(()=>fs.rmSync(root,{recursive:true,force:true}));
    return root;
}
function write(file, value='sample') {
    fs.mkdirSync(path.dirname(file),{recursive:true});
    fs.writeFileSync(file,value);
}
test('upgrade preserves license, storage, settings, output and existing database directory',t=>{
    const root = fixture(t);
    const paths = {'.pdfutil/storage/pdfutil-raw/doc':'storage/doctrans-raw/doc','logs/pdfutil.log':'logs/doctrans.log','.pdfutil/license/key':'license/key','.pdfutil/storage/item':'storage/item',
        'data/tasks':'database/tasks','output/file':'output/file','config/settings':'config/settings',
        'electron/profile':'cache/electron/profile','appdata/preferences':'cache/appdata/preferences',
        '.pdfutil/unknown':'legacy/unknown'};
    fs.mkdirSync(path.join(root,'database'));
    for (const file of Object.keys(paths)) write(path.join(root,file),file);
    runtime.prepareData(root);
    runtime.prepareData(root);
    for (const [from,to] of Object.entries(paths)) assert.equal(fs.readFileSync(path.join(root,to),'utf8'),from);
    assert.equal(fs.existsSync(path.join(root,'.pdfutil')),false);
});
test('conflicts stop migration before moving license',t=>{
    const root = fixture(t);
    for (const file of ['.pdfutil/license/key','database/tasks','data/tasks']) write(path.join(root,file),file);
    assert.throws(()=>runtime.prepareData(root),/同名/);
    assert.ok(fs.existsSync(path.join(root,'.pdfutil/license/key')));
    assert.equal(fs.readFileSync(path.join(root,'database/tasks'),'utf8'),'database/tasks');
});
test('reject linked destination',t=>{
    const root = fixture(t);
    fs.symlinkSync(fixture(t),path.join(root,'database'),'junction');
    assert.throws(()=>runtime.prepareData(root),/链接/);
});
test('remove only expired, marked, inactive sessions',async t=>{
    const root = fixture(t);
    runtime.prepareData(root);
    const old = runtime.newSession(root), active = runtime.newSession(root), recent = runtime.newSession(root);
    const plain = path.join(root,'temp','session-abcdef');
    write(path.join(plain,'mine'));
    for (const dir of [old,active,plain]) fs.utimesSync(dir,1,1);
    await runtime.cleanSessions(root,active);
    assert.ok(!fs.existsSync(old));
    for (const dir of [active,plain,recent]) assert.ok(fs.existsSync(dir));
});
test('startup reports empty files and unmaterialized LFS pointers together',t=>{
    const root = fixture(t);
    for (const file of runtime.required) write(path.join(root,file));
    runtime.checkRuntime(root);
    write(path.join(root,runtime.required[0]),'');
    write(path.join(root,runtime.required.at(-1)),'version https://git-lfs.github.com/spec/v1');
    assert.throws(()=>runtime.checkRuntime(root),/java.exe[\s\S]*ppocr_keys/);
});
test('uninstall requires explicit confirmation and skips reparse points',()=>{
    const source = fs.readFileSync(path.join(__dirname,'../electron-app/installer.nsh'),'utf8');
    assert.match(source,/MB_DEFBUTTON2.*永久删除/);
    assert.match(source,/IfSilent done\s+StrCmp \$RemoveData 1 0 done/);
    assert.match(source,/Function un.RemoveOwned[\s\S]*?0x400[\s\S]*?FindFirst/);
});
