'use strict';
const fs = require('node:fs');
const {createHash,createPublicKey} = require('node:crypto');
const index = require('../../docs/third-party/pdf-render/7309-sources.json');
const lock = require('./release-lock.json');
const {productVersion} = require('./pe-product-version.cjs');
const groups = ['python','rapidocr','onnxruntime','numpy','opencv','models','libreoffice',
    'webview2','webview2-loader','go','frontend','nsis'];
const releaseFile = 'third-party/offline-release.json';
// Exact upstream wrapper texts from go-pdfium v1.15.0 and wazero v1.9.0.
// These are separate from the still-unresolved PDFium engine inventory. A
// payload's own hashes cannot approve a substitute or truncated legal text.
const wrapperNotices = Object.freeze({
    'go-pdfium-MIT.txt':'fd871478ba874c3e1736c691e3ca89a350ab769db6c7aac9818024f912afb488',
    'wazero-Apache-2.0.txt':'c46f033d017a5af71a1de0105ec56c41bd47f81a0bbdf779fffe316336dc7c1f',
    'wazero-NOTICE.txt':'e6f0c5c151a3ff1eba8f5930a31ec084ca6d7adda43c8675ab81f7d36af50b4f'
});
function sha(file) {
    const stat = fs.lstatSync(file);
    if (!stat.isFile() || stat.nlink !== 1) throw Error('Expected single regular file: '+file);
    const hash = createHash('sha256'), buf=Buffer.alloc(1024*256);
    const fd=fs.openSync(file,'r');
    try {
        let count;
        while ((count=fs.readSync(fd,buf,0,buf.length,null))>0) hash.update(buf.subarray(0,count));
        return hash.digest('hex');
    } finally {fs.closeSync(fd);}
}
function readJSON(file) {
    return JSON.parse(fs.readFileSync(file,'utf8').replace(/^\uFEFF/,''));
}
function validatePDF(manifest,need) {
    if (manifest.wasmSHA256!==index.wasmSHA256 || manifest.engineRevision!==index.engineRevision ||
        manifest.source!==index.source || manifest.wasmGitBlob!==index.wasmGitBlob)
        throw Error('Missing matching PDFium WASM hash, engine revision 7309 and upstream source');
    const sources=new Map(index.records.filter(r=>r.scope!=='evidence').map(r=>[r.id,r]));
    const paths=new Set();
    for (const kind of ['engine','components']) {
        const items=manifest[kind];
        if (!Array.isArray(items) || !items.length) throw Error('Missing PDFium '+kind+' notices');
        for (const item of items) {
            const ref=sources.get(item?.id);
            if (!ref || (ref.scope==='engine')!==(kind==='engine') ||
                item.file!=='pdfium/'+ref.id+'.txt' || paths.has(item.file) ||
                item.sha256!==ref.sha256 || sha(need('third-party/'+item.file))!==item.sha256)
                throw Error('PDFium '+kind+' notice digest or path invalid: '+item?.id);
            paths.add(item.file);
            sources.delete(item.id);
        }
    }
    for (const exclusion of manifest.excluded ?? []) {
        const ref=sources.get(exclusion?.id);
        if (!ref || ref.scope!=='conditional' || typeof exclusion.reason!=='string' || !exclusion.reason.trim())
            throw Error('Invalid PDFium exclusion: '+exclusion?.id);
        sources.delete(ref.id);
    }
    if (sources.size) throw Error('Unaccounted PDFium notices: '+[...sources.keys()].join(', '));
    return paths;
}
function validateRelease(files,need) {
    const pdf=validatePDF(readJSON(need('third-party/pdfium-release.json')),need);
    const manifest=readJSON(need(releaseFile));
    const outstanding=new Set(groups);
    let webviewVersion;
    const claimed=new Set([...pdf,'pdfium-release.json','offline-release.json']);
    for (const [name,digest] of Object.entries(wrapperNotices)) {
        const file='wrappers/'+name;
        if (sha(need('third-party/'+file))!==digest)
            throw Error('Wrapper notice digest mismatch: '+name);
        claimed.add(file);
    }
    for (const item of manifest.dependencies ?? []) {
        const source=new URL(item.source);
        if (source.protocol!=='https:' || source.username || source.password ||
            /(^|\.)(example|test|invalid|localhost)\.?$/i.test(source.hostname) ||
            !outstanding.delete(item.group) || typeof item.version!=='string' || !item.version.trim() ||
            !Array.isArray(item.notices) || !item.notices.length)
            throw Error('Invalid dependency notice: '+item.group);
        if (item.group==='webview2') {
            if (!/^[1-9]\d{0,4}(?:\.(?:0|[1-9]\d{0,4})){3}$/.test(item.version) ||
                item.version.split('.').some(n=>Number(n)>65535))
                throw Error('Expected a four-part Fixed Version WebView2 build');
            webviewVersion=item.version;
        }
        for (const name of item.notices) {
            if (typeof name!=='string' || !name.startsWith('dependencies/'+item.group+'/') ||
                !/\.(txt|md)$/i.test(name) || claimed.has(name)) throw Error('Invalid notice path: '+name);
            need('third-party/'+name);
            claimed.add(name);
        }
    }
    if (outstanding.size) throw Error('Missing dependency notices: '+[...outstanding].join(', '));
    for (const name of files.keys()) {
        if (name.startsWith('third-party/') && !claimed.has(name.slice(12))) throw Error('Unlisted notice: '+name);
    }
    // The manifest is approved in source control, never by the payload itself.
    // It cannot hash itself. All other distributed inputs must be covered.
    const expected=new Map(Object.entries(manifest.files ?? {}));
    if (expected.size!==files.size-1 || expected.has(releaseFile)) throw Error('Offline file list mismatch');
    for (const name of files.keys()) {
        if (name!==releaseFile && !/^[0-9a-f]{64}$/.test(expected.get(name) || ''))
            throw Error('Missing offline digest: '+name);
    }
    const approved=sha(need(releaseFile));
    if (lock.approvedManifestSHA256!==approved)
        throw Error('Release not approved: '+(lock.blocker || 'manifest SHA256 mismatch'));
    expected.set(releaseFile,approved);
    verifyBytes(files,expected);
    verifyWebViewVersion(files,webviewVersion);
    return {expected,webviewVersion,webviewMajor:Number(webviewVersion.split('.')[0])};
}
function verifyWebViewVersion(files,expected) {
    for (const name of ['webview2/msedgewebview2.exe','webview2/msedge.dll']) {
        let actual;
        try { actual=productVersion(files.get(name)); }
        catch (error) { throw Error(name+': '+error.message); }
        if (actual!==expected)
            throw Error(name+': numeric product version '+actual+' differs from manifest '+expected);
    }
}
function verifyBytes(files,expected) {
    for (const [name,digest] of expected) {
        if (sha(files.get(name))!==digest) throw Error('Offline digest mismatch: '+name);
    }
}
function validateBuild(wasm) {
    if (sha(wasm)!==index.wasmSHA256) throw Error('Cached PDFium WASM digest mismatch');
    const bytes=fs.readFileSync(wasm);
    const blob=createHash('sha1').update('blob '+bytes.length+'\0').update(bytes).digest('hex');
    if (blob!==index.wasmGitBlob) throw Error('Cached PDFium WASM Git blob mismatch');
    const key=(process.env.DOCTRANS_LICENSE_PUBLIC_KEY || '').trim();
    const der=Buffer.from(key,'base64');
    const pub=createPublicKey({key:der,format:'der',type:'spki'});
    if (pub.asymmetricKeyType!=='ec' || pub.asymmetricKeyDetails.namedCurve!=='prime256v1' ||
        pub.export({type:'spki',format:'der'}).toString('base64')!==key)
        throw Error('Require canonical base64 P-256 SPKI public key');
}
if (require.main===module) {
    try {validateBuild(process.argv[2]);}
    catch {console.error('Release blocked: check cached PDFium WASM and formal P-256 public key.');process.exitCode=1;}
}
module.exports={validateRelease,verifyBytes,verifyWebViewVersion,validateBuild,sha,groups,wrapperNotices};
