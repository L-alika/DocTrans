const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs'), path=require('node:path'), os=require('node:os'), crypto=require('node:crypto');
const {spawnSync}=require('node:child_process');
const tool=path.join(__dirname,'../desktop/installer/payload.cjs');
const wasm='8238cc928fcf638751f409cce2417ba33a265e8462e9502bb9d29ef4a01c5eaf';
const digest=b=>crypto.createHash('sha256').update(b).digest('hex');

function fixture(t) {
    const root=fs.mkdtempSync(path.join(os.tmpdir(),'doctrans-release-'));
    t.after(()=>fs.rmSync(root,{recursive:true,force:true}));
    const dirs=['ocr','libreoffice','webview2','third-party','wrappers'].map(n=>path.join(root,'带 空格',n));
    const p=r=>path.join(root,'带 空格',...r.split('/'));
    const write=(r,data='synthetic fixture')=>{ const f=p(r);fs.mkdirSync(path.dirname(f),{recursive:true});fs.writeFileSync(f,data); };
    const del=r=>fs.unlinkSync(p(r));
    const e=Buffer.alloc(96); e.write('MZ');e.writeUInt32LE(64,60);e.write('PE\x00\x00',64);e.writeUInt16LE(0x8664,68);
    for (const r of ['ocr/python/python.exe','ocr/python/python310.dll','libreoffice/program/soffice.exe','libreoffice/program/soffice.bin','webview2/msedgewebview2.exe','webview2/msedge.dll']) write(r,e);
    for (const r of ['ocr/rapidocr_service.py','ocr/rapidocr_wrapper.py','ocr/python/python310.zip','libreoffice/program/fundamental.ini','libreoffice/share/registry/main.xcd','webview2/resources.pak','webview2/icudtl.dat','webview2/locales/zh-CN.pak','wrappers/go-pdfium-MIT.txt','wrappers/wazero-Apache-2.0.txt'])write(r);
    for(const pkg of ['rapidocr_onnxruntime','onnxruntime','numpy','cv2'])write('ocr/python/Lib/site-packages/'+pkg+'/__init__.py');
    function pair(base){for(const k of ['det','rec'])write('ocr/models/'+base+'_'+k+'_infer.onnx',Buffer.alloc(2048,65));}
    pair('ch_PP-OCRv6_medium');write('ocr/models/ch_ppocr_mobile_v2.0_cls_infer.onnx',Buffer.alloc(2048,65));write('ocr/models/ppocr_keys_v6.txt');
    const notice={wasmSHA256:wasm,engineRevision:'7309',source:'https://example.invalid/test',engine:[],components:[]};
    for(const role of ['engine','components']){
        const file='pdfium/'+role+'-notice.txt', content='Synthetic fixture only: '+role;
        write('third-party/'+file,content);
        notice[role]=[{file,sha256:digest(content)}];
    }
    function saveNotice(){write('third-party/pdfium-release.json',JSON.stringify(notice));} saveNotice();
    const run=(mode='check',extra=[])=>spawnSync(process.execPath,[tool,mode,...dirs,...extra],{encoding:'utf8'});
    const ok=()=>{const r=run();assert.equal(r.status,0,r.stderr);return r.stdout;};
    const fails=message=>{const r=run();assert.notEqual(r.status,0);assert.match(r.stderr,message);};
    return {root,dirs,p,write,del,pair,notice,saveNotice,run,ok,fails};
}
test('CLI stages the same complete list it verifies, including Unicode and notices; preserves an existing target',t=>{
    const f=fixture(t);f.write("ocr/文档 O'Brien.txt");
    fs.mkdirSync(f.p('libreoffice/empty directory'));
    assert.match(f.ok(),/v6/);
    const dest=path.join(f.root,'new-payload');
    const result=f.run('stage',[dest]);assert.equal(result.status,0,result.stderr);
    const n=fs.readFileSync(path.join(dest,'components.nsh'),'utf8');
    const installs=[...n.matchAll(/^\s*File "\$\{PAYLOAD_DIR\}\\(.+)"$/gm)].map(m=>m[1]);
    const deletes=[...n.matchAll(/^\s*!insertmacro RemoveOwned "\$INSTDIR\\(.+)"$/gm)].map(m=>m[1]);
    assert.deepEqual(installs,deletes);
    assert.match(n,/CreateDirectory "\$INSTDIR\\libreoffice\\empty directory"/);
    const plus=["ocr\\文档 O'Brien.txt",'webview2\\msedgewebview2.exe','third-party\\wrappers\\go-pdfium-MIT.txt','third-party\\wrappers\\wazero-Apache-2.0.txt','third-party\\pdfium\\components-notice.txt'];
    for(const name of plus)assert.ok(deletes.includes(name),name);
    assert.doesNotMatch(n,/RMDir\s+\/r|Delete.+\*/i);
    assert.equal(fs.readFileSync(path.join(dest,'ocr',"文档 O'Brien.txt"),'utf8'),'synthetic fixture');
    const b=fs.readFileSync(path.join(dest,'components.nsh'));assert.notEqual(f.run('stage',[dest]).status,0);
    assert.deepEqual(fs.readFileSync(path.join(dest,'components.nsh')),b);
});
for (const rel of ['ocr/python/python.exe','ocr/rapidocr_wrapper.py','ocr/python/Lib/site-packages/onnxruntime/__init__.py','ocr/python/python310.zip','ocr/models/ch_ppocr_mobile_v2.0_cls_infer.onnx','libreoffice/program/soffice.bin','libreoffice/share/registry/main.xcd','webview2/msedge.dll','webview2/locales/zh-CN.pak','third-party/pdfium-release.json']) {
    test('CLI blocks incomplete private payload: '+rel,t=>{const f=fixture(t);f.del(rel);f.fails(/Offline payload blocked/);});
}
test('v6 with missing dictionary must not be falsely blessed by v5 fallback',t=>{
    const f=fixture(t); f.pair('ch_PP-OCRv5_mobile');f.del('ocr/models/ppocr_keys_v6.txt');
    f.fails(/ppocr_keys_v6/);f.del('ocr/models/ch_PP-OCRv6_medium_rec_infer.onnx');assert.match(f.ok(),/v5/);
});
test('do not combine two different model versions or approve Git LFS pointers',t=>{
    const f=fixture(t);f.pair('ch_PP-OCRv5_mobile');f.del('ocr/models/ch_PP-OCRv5_mobile_det_infer.onnx');
    f.write('ocr/models/ch_PP-OCRv6_medium_rec_infer.onnx','version https://git-lfs.github.com/spec/v1\n'+'x'.repeat(1100));f.fails(/detector\/recognizer/);
});
test('wrong-architecture WebView2 is not a usable fixed runtime',t=>{
    const f=fixture(t);const r='webview2/msedgewebview2.exe', b=fs.readFileSync(f.p(r));b.writeUInt16LE(0xaa64,68);f.write(r,b);f.fails(/Windows x64/);
});
test('reject user data, private keys and NSIS expansion filenames',t=>{
    const f=fixture(t);
    for (const name of ['ocr/license-private-key.pem','libreoffice/license.dat','ocr/bad$var.txt']) {f.write(name);f.fails(/Private or invalid/);f.del(name);}
    f.write('ocr/DocTrans-Go-Data/history.json');f.fails(/Private or invalid/);
});
test('do not follow linked inputs',t=>{
    const f=fixture(t);const src=path.join(f.root,'original.txt');fs.writeFileSync(src,'keep');
    try{fs.symlinkSync(src,f.p('ocr/extra.txt'),'file');}catch(e){if(e.code==='EPERM'){t.skip('Windows host does not permit creating a symlink');return;}throw e;}
    f.fails(/Link or non-regular/);assert.equal(fs.readFileSync(src,'utf8'),'keep');
});
test('require matching WASM and distinct notice roles/digests; wrapper licenses alone do not qualify',t=>{
    const f=fixture(t);f.notice.wasmSHA256='0'.repeat(64);f.saveNotice();f.fails(/WASM/);
    f.notice.wasmSHA256=wasm;f.notice.engineRevision='wrong';f.saveNotice();f.fails(/7309/);
    f.notice.engineRevision='7309';f.notice.components=[];f.saveNotice();f.fails(/components notices/);
    f.notice.components=[{file:'../wrappers/go-pdfium-MIT.txt',sha256:'0'.repeat(64)}];f.saveNotice();f.fails(/digest or path/);
    f.notice.components=[{file:'pdfium/components-notice.txt',sha256:'0'.repeat(64)}];f.saveNotice();f.fails(/digest or path/);
});
