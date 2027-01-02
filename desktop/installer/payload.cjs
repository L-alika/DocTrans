// Build-time only. This inventory never imports or executes a supplied runtime.
const fs = require('node:fs');
const path = require('node:path');
const {validateRelease,verifyBytes,verifyWebViewVersion,wrapperNotices} = require('./release.cjs');

const {wasmSHA256:wasmSHA} = require('../../docs/third-party/pdf-render/7309-sources.json');
const variants = [
    ['v6', 'ch_PP-OCRv6_medium', 'ppocr_keys_v6.txt'],
    ['v5', 'ch_PP-OCRv5_mobile', null],
    ['v4', 'ch_PP-OCRv4', 'ppocr_keys_v1.txt'],
];

const natural = (a,b) => a < b ? -1 : a > b ? 1 : 0;
function checkName(s) {
    if (/[<>:"/\\|?*$\x00-\x1f]/.test(s) || /[. ]$/.test(s) ||
        /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\.|$)/i.test(s) ||
        /^(?:\.git|\.env(?:\..*)?|DocTrans-Go-Data|license\.dat|trial\.json|machine-id)$/i.test(s) ||
        /license-private|\.(key|pfx|p12|ppk|jks|kdbx|ovpn)$|^id_(rsa|dsa|ecdsa|ed25519)$|^\.ssh$/i.test(s)) throw Error('Private or invalid Windows payload name: '+s);
}
function inventory(root, prefix, entries, dirs) {
    if (!root) throw Error('Missing private runtime directory: '+prefix);
    const base = path.resolve(root);
    for (let current=base; ; current=path.dirname(current)) {
        if (!fs.lstatSync(current).isDirectory()) throw Error('Linked or invalid runtime root: '+prefix);
        if (path.dirname(current)===current) break;
    }
    function visit(dir, rel) {
        dirs.add(rel);
        const seen = new Set();
        for (const name of fs.readdirSync(dir).sort(natural)) {
            checkName(name);
            if (seen.has(name.toLowerCase())) throw Error('Duplicate Windows filename: '+rel+'/'+name);
            seen.add(name.toLowerCase());
            const src = path.join(dir,name), dest = rel+'/'+name;
            const st = fs.lstatSync(src); // Do not follow junctions, symlinks or devices.
            if (dest.length>220) throw Error('Component path too long for installer: '+dest);
            if (st.isFile() && (st.nlink!==1 || /-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----/.test(readAt(src,4096).toString('latin1'))))
                throw Error('Private or invalid linked file: '+dest);
            if (st.isDirectory()) visit(src,dest);
            else if (st.isFile()) entries.set(dest,src);
            else throw Error('Link or non-regular payload entry: '+dest);
        }
    }
    visit(base,prefix);
}
// Read a header, never whole executables or model weights.
function readAt(file, len, pos=0) {
    const fd = fs.openSync(file,'r');
    try {
        const b = Buffer.alloc(len);
        return b.subarray(0,fs.readSync(fd,b,0,len,pos));
    } finally { fs.closeSync(fd); }
}
function pe64(file) {
    const dos = readAt(file,64);
    if (dos.length !== 64 || dos.toString('ascii',0,2)!=='MZ') return false;
    const pe = readAt(file,6,dos.readUInt32LE(60));
    return pe.length===6 && pe.readUInt32LE(0)===0x4550 && pe.readUInt16LE(4)===0x8664;
}
function planPayload(roots, wrapperDir) {
    const files = new Map(), dirs = new Set();
    for (const prefix of ['ocr','libreoffice','webview2','third-party']) inventory(roots[prefix],prefix,files,dirs);
    for (const name of Object.keys(wrapperNotices)) {
        const p = path.join(wrapperDir,name), rel = 'third-party/wrappers/'+name;
        if ([...files.keys()].some(f=>f.toLowerCase()==='third-party/wrappers') || files.has(rel) || [...dirs].some(d => d.toLowerCase()==='third-party/wrappers'))
            throw Error('Reserved notice directory: third-party/wrappers');
        if (!fs.existsSync(wrapperDir) || !fs.lstatSync(wrapperDir).isDirectory() || !fs.existsSync(p) || !fs.lstatSync(p).isFile() || !fs.statSync(p).size) throw Error('Missing wrapper notice: '+name);
        files.set(rel,p);
    }
    dirs.add('third-party/wrappers');
    function valid(rel, min=1) {
        const file = files.get(rel);
        return Boolean(file && fs.statSync(file).size>=min && !readAt(file,64).includes('git-lfs'));
    }
    function need(rel,min) {
        if (!valid(rel,min)) throw Error('Missing, empty or pointer-only payload: '+rel);
        return files.get(rel);
    }
    function exe(rel) { if (!pe64(need(rel))) throw Error('Not a Windows x64 PE: '+rel); }
    exe('ocr/python/python.exe');
    const candidates = [...files.keys()].filter(p => /^ocr\/python\/python3\d+\.dll$/i.test(p));
    const py = candidates.find(p=>pe64(files.get(p)) && (valid(p.replace(/\.dll$/i,'.zip')) || valid('ocr/python/Lib/os.py')));
    if (!py) throw Error('Missing matching embedded Python x64 DLL and standard library');
    for (const pkg of ['rapidocr_onnxruntime','onnxruntime','numpy','cv2']) need('ocr/python/Lib/site-packages/'+pkg+'/__init__.py');
    for (const script of ['rapidocr_service.py','rapidocr_wrapper.py']) need('ocr/'+script);
    for (const name of files.keys()) {
        if (name.startsWith('ocr/models/') && /\.onnx$/i.test(name) && !valid(name,1024))
            throw Error('Invalid detector/recognizer or auxiliary model: '+name);
    }
    const variant = variants.find(([,base])=>['det','rec'].every(kind=>valid('ocr/models/'+base+'_'+kind+'_infer.onnx',1024)));
    if (!variant) throw Error('Missing usable PP-OCR detector/recognizer pair in ocr/models');
    need('ocr/models/ch_ppocr_mobile_v2.0_cls_infer.onnx',1024);
    if (variant[2]) need('ocr/models/'+variant[2]);
    exe('libreoffice/program/soffice.exe');
    exe('libreoffice/program/soffice.bin');
    need('libreoffice/program/fundamental.ini'); need('libreoffice/share/registry/main.xcd');
    exe('webview2/msedgewebview2.exe');
    exe('webview2/msedge.dll'); need('webview2/icudtl.dat'); need('webview2/resources.pak');
    if (![...files.keys()].some(p=>/^webview2\/locales\/[^/]+\.pak$/i.test(p)&&valid(p))) throw Error('Missing Fixed Version WebView2 locales/*.pak');

    const {expected,webviewVersion,webviewMajor}=validateRelease(files,need);
    return {files,dirs,model:variant[0],expected,webviewVersion,webviewMajor};
}
// Generate both directions from one immutable staged file list. Never glob or
// recursively delete the chosen install directory, even when it contains leftovers.
function nsisPlan(plan) {
    const dirs = [...plan.dirs].sort(natural);
    const files = [...plan.files.keys()].sort(natural);
    const win = p=>p.replaceAll('/','\\');
    const nl = '\r\n', out=['; generated UTF-8; do not edit','!macro ScanPayloadPaths'];
    for (const p of [...dirs,...files]) out.push('  !insertmacro RejectReparse "$INSTDIR\\'+win(p)+'"');
    out.push('!macroend','!macro InstallPayload');
    const parents = new Set([...dirs,...files].map(p=>path.posix.dirname(p)));
    // NSIS File stages non-empty paths, but some portable runtimes also
    // contain intentionally empty directories. Preserve those too.
    for (const dir of dirs.filter(p=>!parents.has(p))) out.push('  CreateDirectory "$INSTDIR\\'+win(dir)+'"');
    let prev='';
    for (const p of files) {
        const dir=path.posix.dirname(p);
        if (dir!==prev) { out.push('  SetOutPath "$INSTDIR\\'+win(dir)+'"'); prev=dir; }
        out.push('  File "'+'$'+'{PAYLOAD_DIR}\\'+win(p)+'"');
    }
    out.push('!macroend','!macro RemovePayload');
    for (const p of files) out.push('  !insertmacro RemoveOwned "$INSTDIR\\'+win(p)+'"');
    for (const p of dirs.reverse()) out.push('  RMDir "$INSTDIR\\'+win(p)+'"');
    out.push('!macroend','');
    return '\uFEFF'+out.join(nl);
}
function main(args) {
    const [mode,ocr,office,webview,notices,wrappers,dest] = args;
    if (!['check','stage'].includes(mode) || !wrappers || (mode==='stage' && !dest)) throw Error('Usage: payload.cjs check|stage OCR OFFICE WEBVIEW2 NOTICES WRAPPERS [NEW_PAYLOAD]');
    const plan = planPayload({ocr,libreoffice:office,webview2:webview,'third-party':notices},wrappers);
    if (mode==='stage') {
        if (/[\x24"\r\n]/.test(path.resolve(dest))) throw Error('Unsafe NSIS staging path');
        for (const input of [ocr,office,webview,notices,wrappers]) {
            const rel=path.relative(path.resolve(input),path.resolve(dest));
            if (!path.isAbsolute(rel) && rel!=='..' && !rel.startsWith('..'+path.sep))
                throw Error('Payload output must be outside component inputs');
        }
        fs.mkdirSync(dest); // Never erase, merge into, or overwrite an old payload.
        for (const dir of [...plan.dirs].sort(natural)) fs.mkdirSync(path.join(dest,dir),{recursive:true});
        for (const [rel,src] of plan.files) fs.copyFileSync(src,path.join(dest,rel),fs.constants.COPYFILE_EXCL);
        const copies=new Map([...plan.files.keys()].map(rel=>[rel,path.join(dest,rel)]));
        verifyBytes(copies,plan.expected);
        verifyWebViewVersion(copies,plan.webviewVersion);
        fs.writeFileSync(path.join(dest,'components.nsh'),nsisPlan(plan),{flag:'wx'});
    }
    console.log('Offline payload layout OK: '+plan.model+', '+plan.files.size+' component files; declared/checked Fixed Version WebView2 '+plan.webviewVersion+'. Not runtime or clean-machine acceptance.');
}
if (require.main===module) try { main(process.argv.slice(2)); } catch (e) { console.error('Offline payload blocked: '+e.message); process.exitCode=1; }
module.exports={planPayload,nsisPlan,main,wasmSHA};
