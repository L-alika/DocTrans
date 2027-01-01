// Build-time only. This inventory never imports or executes a supplied runtime.
const fs = require('node:fs');
const path = require('node:path');
const {createHash} = require('node:crypto');

const wasmSHA = '8238cc928fcf638751f409cce2417ba33a265e8462e9502bb9d29ef4a01c5eaf';
const variants = [
    ['v6', 'ch_PP-OCRv6_medium', 'ppocr_keys_v6.txt'],
    ['v5', 'ch_PP-OCRv5_mobile', null],
    ['v4', 'ch_PP-OCRv4', 'ppocr_keys_v1.txt'],
];
const sha = f => createHash('sha256').update(fs.readFileSync(f)).digest('hex');
const natural = (a,b) => a < b ? -1 : a > b ? 1 : 0;
function checkName(s) {
    if (/[<>:"/\\|?*$\x00-\x1f]/.test(s) || /[. ]$/.test(s) ||
        /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\.|$)/i.test(s) ||
        /^(?:\.git|\.env(?:\..*)?|DocTrans-Go-Data|license\.dat|trial\.json|machine-id)$/i.test(s) ||
        /license-private|\.pfx$|\.p12$/i.test(s)) throw Error('Private or invalid Windows payload name: '+s);
}
function inventory(root, prefix, entries, dirs) {
    if (!root) throw Error('Missing private runtime directory: '+prefix);
    const base = path.resolve(root);
    if (!fs.lstatSync(base).isDirectory()) throw Error('Expected real directory (no links): '+prefix);
    function visit(dir, rel) {
        dirs.add(rel);
        const seen = new Set();
        for (const name of fs.readdirSync(dir).sort(natural)) {
            checkName(name);
            if (seen.has(name.toLowerCase())) throw Error('Duplicate Windows filename: '+rel+'/'+name);
            seen.add(name.toLowerCase());
            const src = path.join(dir,name), dest = rel+'/'+name;
            const st = fs.lstatSync(src); // Do not follow junctions, symlinks or devices.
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
    for (const name of ['go-pdfium-MIT.txt','wazero-Apache-2.0.txt']) {
        const p = path.join(wrapperDir,name), rel = 'third-party/wrappers/'+name;
        if (files.has(rel) || [...dirs].some(d => d.toLowerCase()==='third-party/wrappers'))
            throw Error('Reserved notice directory: third-party/wrappers');
        if (!fs.lstatSync(p).isFile() || !fs.statSync(p).size) throw Error('Missing wrapper notice: '+name);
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

    const manifest = JSON.parse(fs.readFileSync(need('third-party/pdfium-release.json'),'utf8').replace(/^\uFEFF/,''));
    if (manifest.wasmSHA256!==wasmSHA || manifest.engineRevision!=='7309' || !/^https:\/\//.test(manifest.source||''))
        throw Error('Missing matching PDFium WASM hash, engine revision 7309 and upstream source');
    for (const kind of ['engine','components']) {
        const items = manifest[kind];
        if (!Array.isArray(items) || !items.length) throw Error('Missing PDFium '+kind+' notices');
        for (const n of items) {
            if (!n || !/^pdfium\/(?!.*(?:\/\/|\\|\.\.\/))[^:]+$/.test(n.file||'') || !/^[0-9a-f]{64}$/.test(n.sha256||'') ||
                sha(need('third-party/'+n.file))!==n.sha256) throw Error('PDFium '+kind+' notice digest or path invalid');
        }
    }
    return {files,dirs,model:variant[0]};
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
        fs.mkdirSync(dest); // Never erase, merge into, or overwrite an old payload.
        for (const dir of [...plan.dirs].sort(natural)) fs.mkdirSync(path.join(dest,dir),{recursive:true});
        for (const [rel,src] of plan.files) fs.copyFileSync(src,path.join(dest,rel),fs.constants.COPYFILE_EXCL);
        fs.writeFileSync(path.join(dest,'components.nsh'),nsisPlan(plan),{flag:'wx'});
    }
    console.log('Offline payload layout OK: '+plan.model+', '+plan.files.size+' component files. Not runtime or clean-machine acceptance.');
}
if (require.main===module) try { main(process.argv.slice(2)); } catch (e) { console.error('Offline payload blocked: '+e.message); process.exitCode=1; }
module.exports={planPayload,nsisPlan,main,wasmSHA};
