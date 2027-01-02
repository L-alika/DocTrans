const test=require('node:test');
const versionedPE = require('./helpers/webview-version-fixture.cjs');
const assert=require('node:assert/strict');
const fs=require('node:fs'), path=require('node:path'), os=require('node:os'), crypto=require('node:crypto');
const {spawnSync}=require('node:child_process');
const tool=path.join(__dirname,'../desktop/installer/payload.cjs');
const wasm='8238cc928fcf638751f409cce2417ba33a265e8462e9502bb9d29ef4a01c5eaf';
const digest=b=>crypto.createHash('sha256').update(b).digest('hex');

const sourceIndex=require('../docs/third-party/pdf-render/7309-sources.json');
const {groups,wrapperNotices}=require('../desktop/installer/release.cjs');
const wrapperSource=path.join(__dirname,'../docs/third-party/pdf-render');
function fixture(t) {
    const root=fs.mkdtempSync(path.join(os.tmpdir(),'doctrans-release-'));
    t.after(()=>fs.rmSync(root,{recursive:true,force:true}));
    const dirs=['ocr','libreoffice','webview2','third-party','wrappers'].map(n=>path.join(root,'带 空格',n));
    const p=r=>path.join(root,'带 空格',...r.split('/'));
    const write=(r,data='synthetic fixture')=>{ const f=p(r);fs.mkdirSync(path.dirname(f),{recursive:true});fs.writeFileSync(f,data); };
    const del=r=>fs.unlinkSync(p(r));
    const e=Buffer.alloc(96); e.write('MZ');e.writeUInt32LE(64,60);e.write('PE\x00\x00',64);e.writeUInt16LE(0x8664,68);
    for (const r of ['ocr/python/python.exe','ocr/python/python310.dll','libreoffice/program/soffice.exe','libreoffice/program/soffice.bin']) write(r,e);
    for (const r of ['webview2/msedgewebview2.exe','webview2/msedge.dll']) write(r,versionedPE());
    for (const r of ['ocr/rapidocr_service.py','ocr/rapidocr_wrapper.py','ocr/python/python310.zip','libreoffice/program/fundamental.ini','libreoffice/share/registry/main.xcd','webview2/resources.pak','webview2/icudtl.dat','webview2/locales/zh-CN.pak'])write(r);
    for (const name of Object.keys(wrapperNotices)) write('wrappers/'+name,fs.readFileSync(path.join(wrapperSource,name)));
    for(const pkg of ['rapidocr_onnxruntime','onnxruntime','numpy','cv2'])write('ocr/python/Lib/site-packages/'+pkg+'/__init__.py');
    function pair(base){for(const k of ['det','rec'])write('ocr/models/'+base+'_'+k+'_infer.onnx',Buffer.alloc(2048,65));}
    pair('ch_PP-OCRv6_medium');write('ocr/models/ch_ppocr_mobile_v2.0_cls_infer.onnx',Buffer.alloc(2048,65));write('ocr/models/ppocr_keys_v6.txt');
    // A disposable mirror of the production CLI, with an entirely synthetic
    // trust root. Production has no switch or environment override for this.
    const cli=p('test/desktop/installer/payload.cjs');
    for (const name of ['payload.cjs','release.cjs','pe-product-version.cjs']) write('test/desktop/installer/'+name,fs.readFileSync(path.join(path.dirname(tool),name)));
    const index=structuredClone(sourceIndex);
    const notice={wasmSHA256:wasm,engineRevision:'7309',source:index.source,wasmGitBlob:index.wasmGitBlob,engine:[],components:[],excluded:[]};
    for(const record of index.records){
        if(record.scope==='evidence') continue;
        if(record.scope==='conditional'){notice.excluded.push({id:record.id,reason:'synthetic fixture'});continue;}
        const file='pdfium/'+record.id+'.txt',content='Synthetic fixture only: '+record.id;
        write('third-party/'+file,content);
        record.sha256=digest(content);
        notice[record.scope==='engine'?'engine':'components'].push({id:record.id,file,sha256:record.sha256});
    }
    write('test/docs/third-party/pdf-render/7309-sources.json',JSON.stringify(index));
    function saveNotice(){write('third-party/pdfium-release.json',JSON.stringify(notice));} saveNotice();
    const release={dependencies:groups.map(group=>{
        const file='dependencies/'+group+'/notice.txt';
        write('third-party/'+file,'synthetic '+group);
        return {group,source:'https://github.com/synthetic/'+group,version:group==='webview2'?'120.0.0.0':'fixture',notices:[file]};
    })};
    function approve(){
        release.files={};
        for(const dir of dirs)for(const entry of fs.readdirSync(dir,{recursive:true,withFileTypes:true})){
            if(!entry.isFile())continue;
            const file=path.join(entry.parentPath || entry.path,entry.name);
            const rel=path.relative(p(''),file).split(path.sep).join('/').replace(/^wrappers\//,'third-party/wrappers/');
            if(rel!=='third-party/offline-release.json') release.files[rel]=digest(fs.readFileSync(file));
        }
        const manifest=JSON.stringify(release);
        write('third-party/offline-release.json',manifest);
        write('test/desktop/installer/release-lock.json',JSON.stringify({approvedManifestSHA256:digest(manifest)}));
    }
    approve();
    const run=(mode='check',extra=[],script=cli)=>spawnSync(process.execPath,[script,mode,...dirs,...extra],{encoding:'utf8'});
    const ok=()=>{const r=run();assert.equal(r.status,0,r.stderr);return r.stdout;};
    const fails=message=>{const r=run();assert.notEqual(r.status,0);assert.match(r.stderr,message);};
    return {root,dirs,p,write,del,pair,notice,saveNotice,approve,release,run,ok,fails};
}
test('CLI stages the same complete list it verifies, including Unicode and notices; preserves an existing target',t=>{
    const f=fixture(t);f.write("ocr/文档 O'Brien.txt");
    fs.mkdirSync(f.p('libreoffice/empty directory'));
    f.approve();assert.match(f.ok(),/v6/);
    const dest=path.join(f.root,'new-payload');
    const result=f.run('stage',[dest]);assert.equal(result.status,0,result.stderr);
    const n=fs.readFileSync(path.join(dest,'components.nsh'),'utf8');
    const installs=[...n.matchAll(/^\s*File "\$\{PAYLOAD_DIR\}\\(.+)"$/gm)].map(m=>m[1]);
    const deletes=[...n.matchAll(/^\s*!insertmacro RemoveOwned "\$INSTDIR\\(.+)"$/gm)].map(m=>m[1]);
    assert.deepEqual(installs,deletes);
    assert.match(n,/CreateDirectory "\$INSTDIR\\libreoffice\\empty directory"/);
    const plus=["ocr\\文档 O'Brien.txt",'webview2\\msedgewebview2.exe','third-party\\wrappers\\go-pdfium-MIT.txt','third-party\\wrappers\\wazero-Apache-2.0.txt','third-party\\wrappers\\wazero-NOTICE.txt','third-party\\pdfium\\abseil.txt'];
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
    f.fails(/ppocr_keys_v6/);f.del('ocr/models/ch_PP-OCRv6_medium_rec_infer.onnx');f.approve();assert.match(f.ok(),/v5/);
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
    f.notice.components=[{file:'pdfium/abseil.txt',sha256:'0'.repeat(64)}];f.saveNotice();f.fails(/digest or path/);
});
test('real checkout refuses self-certified notices and never stages before approval',t=>{
    const f=fixture(t),dest=path.join(f.root,'blocked');
    for(const mode of ['check','stage']){
        const r=f.run(mode,[dest],tool);
        assert.notEqual(r.status,0);
        assert.match(r.stderr,/PDFium engine notice/);
        assert.equal(fs.existsSync(dest),false);
    }
    assert.equal(require('../desktop/installer/release-lock.json').approvedManifestSHA256,null);
    f.write('test/desktop/installer/release-lock.json','{"approvedManifestSHA256":null}');
    f.fails(/Release not approved/);
});
test('pinned PDFium provenance and full component accounting',t=>{
    const f=fixture(t);f.notice.source='https://example.invalid';f.saveNotice();f.fails(/upstream/);
    f.notice.source=sourceIndex.source;f.notice.components.push(f.notice.engine[0]);f.saveNotice();f.fails(/digest or path/);
    f.notice.components.pop();const omitted=f.notice.components.pop();f.saveNotice();f.fails(/Unaccounted/);
    f.notice.excluded.push({id:omitted.id,reason:'skip'});f.saveNotice();f.fails(/Invalid PDFium exclusion/);
});
test('review must cover all runtime bytes, dependencies and notice files',t=>{
    const f=fixture(t);f.write('webview2/resources.pak','changed');f.fails(/digest mismatch/);
    f.write('ocr/injected.exe');f.fails(/file list mismatch/);
    f.del('ocr/injected.exe');f.release.dependencies.pop();f.approve();f.fails(/Missing dependency notices/);
});
test('extra private material, hardlinks and reserved notice collisions are blocked',t=>{
    const f=fixture(t);
    f.write('ocr/unknown.key');f.fails(/Private or invalid/);f.del('ocr/unknown.key');
    f.write('ocr/secret.pem','-----BEGIN PRIVATE KEY-----');f.fails(/Private or invalid/);f.del('ocr/secret.pem');
    f.write('third-party/Wrappers');f.fails(/Reserved notice/);f.del('third-party/Wrappers');
    fs.linkSync(f.p('ocr/rapidocr_service.py'),f.p('ocr/link.py'));f.fails(/linked file/);
});

test('source records use immutable revisions and distinguish complete files from header notices',()=>{
    const {records}=sourceIndex;
    assert.equal(new Set(records.map(r=>r.id)).size,records.length);
    assert.deepEqual(records.filter(r=>r.scope==='engine').map(r=>r.id),['pdfium']);
    for(const r of records){
        assert.match(r.source,/^https:\/\/(?:[a-z]+\.googlesource\.com|raw\.githubusercontent\.com)\/.+\/[a-f0-9]{40}\//);
        assert.match(r.sha256,/^[a-f0-9]{64}$/);
        if(r.firstLines)assert.match(r.sourceSHA256,/^[a-f0-9]{64}$/);
    }
    for(const id of ['ijg','libjpeg_turbo','zlib-header','freetype','llvm-libc','compiler-rt','musl','emscripten','recipe-08-licenses.sh'])
        assert.ok(records.some(r=>r.id===id),id);
});
test('build gate binds SHA256 and Git blob to a canonical P-256 public key',t=>{
    const f=fixture(t), file=f.p('sample.wasm'), data=Buffer.from('synthetic, non-executable');
    const cli=f.p('test/desktop/installer/release.cjs');
    const index=structuredClone(sourceIndex);
    index.wasmSHA256=digest(data);
    index.wasmGitBlob=crypto.createHash('sha1').update('blob '+data.length+'\0').update(data).digest('hex');
    f.write('test/docs/third-party/pdf-render/7309-sources.json',JSON.stringify(index));
    f.write('sample.wasm',data);
    const key=crypto.generateKeyPairSync('ec',{namedCurve:'prime256v1'}).publicKey.export({type:'spki',format:'der'}).toString('base64');
    const run=value=>spawnSync(process.execPath,[cli,file],{env:{...process.env,DOCTRANS_LICENSE_PUBLIC_KEY:value}}).status;
    assert.equal(run(key),0);
    for(const value of ['', 'REPLACE_WITH_FORMAL_LICENSE_PUBLIC_KEY',key+' -X extra'])assert.notEqual(run(value),0);
    index.wasmGitBlob='0'.repeat(40);
    f.write('test/docs/third-party/pdf-render/7309-sources.json',JSON.stringify(index));
    assert.notEqual(run(key),0);
    f.write('sample.wasm','other bytes');
    assert.notEqual(run(key),0);
});

test('wazero NOTICE must be part of the staged distribution',t=>{
    const f=fixture(t),dest=path.join(f.root,'notice-payload');
    const r=f.run('stage',[dest]);assert.equal(r.status,0,r.stderr);
    const target=path.join(dest,'third-party/wrappers/wazero-NOTICE.txt');
    assert.ok(fs.existsSync(target),'approved synthetic staging omitted upstream wazero NOTICE');
    assert.equal(digest(fs.readFileSync(target)),'e6f0c5c151a3ff1eba8f5930a31ec084ca6d7adda43c8675ab81f7d36af50b4f');
});


test('official wrapper texts are byte-pinned, independent of synthetic manifest approval',t=>{
    assert.deepEqual(Object.keys(wrapperNotices),['go-pdfium-MIT.txt','wazero-Apache-2.0.txt','wazero-NOTICE.txt']);
    for(const [name,sha] of Object.entries(wrapperNotices))
        assert.equal(digest(fs.readFileSync(path.join(wrapperSource,name))),sha,name);
    const original=fs.readFileSync(path.join(wrapperSource,'wazero-NOTICE.txt'));
    assert.equal(original.length,42);
    const f=fixture(t),notice='wrappers/wazero-NOTICE.txt';
    f.del(notice);f.approve();f.fails(/Missing wrapper notice: wazero-NOTICE\.txt/);
    // A freshly generated synthetic approved manifest still cannot bless changed
    // attribution text. Include line-ending corruption, not just a stale hash.
    f.write(notice,Buffer.from(original.toString('utf8').replace(/\n/g,'\r\n')));
    f.approve();f.fails(/Wrapper notice digest mismatch: wazero-NOTICE\.txt/);
    f.write(notice,'modified attribution');f.approve();f.fails(/Wrapper notice digest mismatch: wazero-NOTICE\.txt/);
    f.write(notice,original);f.approve();assert.match(f.ok(),/v6/);
    for(const name of ['go-pdfium-MIT.txt','wazero-Apache-2.0.txt']){
        f.write('wrappers/'+name,'tampered license');f.approve();f.fails(new RegExp('Wrapper notice digest mismatch: '+name));
        f.write('wrappers/'+name,fs.readFileSync(path.join(wrapperSource,name)));f.approve();
    }
    assert.match(f.ok(),/v6/);
});

test('offline manifest cannot omit the automatic wazero attribution',t=>{
    const f=fixture(t);
    delete f.release.files['third-party/wrappers/wazero-NOTICE.txt'];
    const manifest=JSON.stringify(f.release);
    // Only the disposable synthetic test mirror's approval is recomputed.
    f.write('third-party/offline-release.json',manifest);
    f.write('test/desktop/installer/release-lock.json',JSON.stringify({approvedManifestSHA256:digest(manifest)}));
    f.fails(/Offline file list mismatch/);
    assert.equal(require('../desktop/installer/release-lock.json').approvedManifestSHA256,null);
});

const browserExe = 'webview2/msedgewebview2.exe', browserDll = 'webview2/msedge.dll';
function setVersion(f, declared, exe, dll) {
    f.release.dependencies.find(item=>item.group==='webview2').version=declared;
    if (exe) f.write(browserExe,exe);
    if (dll) f.write(browserDll,dll);
    f.approve(); // Synthetic test mirror only; production release-lock stays null.
}
test('version preflight: reject a consistently hashed pair whose numeric product version disagrees with the manifest',t=>{
    const f=fixture(t), bytes=versionedPE([159,0,4402,55]);
    setVersion(f,'159.0.4402.54',bytes,bytes);
    f.fails(/msedgewebview2\.exe.*159\.0\.4402\.55.*159\.0\.4402\.54/);
});
test('version preflight: reject mixed fixed runtime EXE and DLL releases before staging anything',t=>{
    const f=fixture(t);setVersion(f,'159.0.4402.55',versionedPE([159,0,4402,55]),versionedPE([159,0,4401,55]));
    const dest=path.join(f.root,'not-staged'),res=f.run('stage',[dest]);
    assert.notEqual(res.status,0);assert.match(res.stderr,/msedge\.dll.*159\.0\.4401\.55.*159\.0\.4402\.55/);
    assert.equal(fs.existsSync(dest),false);
});
test('version preflight: reject an x64 file lacking a readable product-version resource',t=>{
    const f=fixture(t);const missing=versionedPE();missing.writeUInt32LE(0,64+24+128);
    setVersion(f,'120.0.0.0',missing,versionedPE());f.fails(/msedgewebview2\.exe.*version/i);
});
test('version preflight: reject a version declaration outside canonical Windows WORD limits',t=>{
    const f=fixture(t);for (const version of ['159.0.4402.65536','159.00.4402.55']) {
        setVersion(f,version,versionedPE([159,0,4402,55]),versionedPE([159,0,4402,55]));
        f.fails(/four-part Fixed Version WebView2/);
    }
});
test('version preflight: disagreeing version resources in two locales need review',t=>{
    const f=fixture(t);setVersion(f,'159.0.4402.55',versionedPE([159,0,4402,55],[159,0,4402,54]),versionedPE([159,0,4402,55]));
    f.fails(/msedgewebview2\.exe.*conflicting product versions/i);
});
test('version preflight: matching numeric product versions pass even when file version differs',t=>{
    const f=fixture(t),version=[159,0,4402,55],exe=versionedPE(version,version,[42,1,0,0]),dll=versionedPE(version,undefined,[63,1,0,0]);
    setVersion(f,'159.0.4402.55',exe,dll);const dest=path.join(f.root,'ok-stage');
    const result=f.run('stage',[dest]);assert.equal(result.status,0,result.stderr);
    assert.deepEqual(fs.readFileSync(path.join(dest,browserExe)),exe);
    assert.deepEqual(fs.readFileSync(path.join(dest,browserDll)),dll);
});

test('numeric version reader: tolerate a remote raw resource section without reading the intervening file',t=>{
    const {productVersion}=require('../desktop/installer/pe-product-version.cjs');
    const root=fs.mkdtempSync(path.join(os.tmpdir(),'doctrans-pe-'));
    t.after(()=>fs.rmSync(root,{recursive:true,force:true}));
    const target=path.join(root,'long.dll'), data=versionedPE([159,0,4402,55]);
    const relocated=32*1024*1024, directory=64+24+240;
    data.writeUInt32LE(relocated,directory+20);
    const fd=fs.openSync(target,'wx');
    try {
        fs.writeSync(fd,data,0,512,0);
        fs.writeSync(fd,data,512,data.length-512,relocated); // sparse gap
    } finally { fs.closeSync(fd); }
    assert.equal(productVersion(target),'159.0.4402.55');
});
test('numeric version reader: reject truncated data and unsupported metadata-table sizes',t=>{
    const {productVersion}=require('../desktop/installer/pe-product-version.cjs');
    const root=fs.mkdtempSync(path.join(os.tmpdir(),'doctrans-pe-'));
    t.after(()=>fs.rmSync(root,{recursive:true,force:true}));
    const target=path.join(root,'invalid.dll');
    let data=versionedPE();
    fs.writeFileSync(target,data.subarray(0,512+256+70));
    assert.throws(()=>productVersion(target),/invalid version metadata/);
    data=versionedPE();data.writeUInt16LE(4097,512+14);fs.writeFileSync(target,data);
    assert.throws(()=>productVersion(target),/unsupported resource table size/);
});
