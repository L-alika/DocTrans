const fs = require('node:fs');
const path = require('node:path');

function stat(file) {
    const info = fs.lstatSync(file, {throwIfNoEntry:false});
    if (info?.isSymbolicLink()) throw new Error('数据路径包含链接，请检查 ' + file);
    return info;
}

function ensure(dir) {
    if (!stat(dir)) fs.mkdirSync(dir);
    if (!stat(dir).isDirectory()) throw new Error('需要文件夹 ' + dir);
}

// Rename within one volume. A partial upgrade can be resumed without replacing files.
function prepareData(root) {
    ensure(root);
    for (const dir of ['config','logs','upload','output','temp','cache','storage','database']) ensure(path.join(root,dir));
    const legacy = path.join(root,'.pdfutil');
    const moves = [];
    const reserved = new Set();
    function plan(from, to) {
        const source = stat(from);
        if (!source) return;
        const target = stat(to);
        if (source.isDirectory() && target?.isDirectory()) {
            for (const name of fs.readdirSync(from)) plan(path.join(from,name),path.join(to,name));
            moves.push(() => fs.rmdirSync(from));
        } else {
            if (target || reserved.has(to.toLowerCase())) throw new Error('升级遇到同名数据，请备份后检查 ' + from + ' 和 ' + to);
            reserved.add(to.toLowerCase());
            moves.push(() => {
                if (stat(to)) throw new Error('目标已存在 ' + to);
                fs.renameSync(from,to);
            });
        }
    }
    function planStorage(dir) {
        if (!stat(dir)) return;
        for (const name of fs.readdirSync(dir)) {
            const clean = name.replace(/^pdfutil-(raw|preview|thumb)$/, 'doctrans-$1');
            const dest = path.join(root,'storage',clean);
            if (path.join(dir,name) !== dest) plan(path.join(dir,name),dest);
        }
    }
    planStorage(path.join(root,'storage'));
    if (stat(legacy)) {
        for (const name of fs.readdirSync(legacy)) {
            if (name === 'storage') {
                const dir = path.join(legacy,name);
                planStorage(dir);
                moves.push(() => fs.rmdirSync(dir));
                continue;
            }
            const dest = new Map([['license','license'],['logs','logs/legacy'],
                ['data','database'],['upload','upload'],['output','output'],['config','config']]).get(name);
            if (!dest) ensure(path.join(root,'legacy'));
            plan(path.join(legacy,name),path.join(root,dest || 'legacy/'+name));
        }
        moves.push(() => fs.rmdirSync(legacy));
    }
    for (const [old,next] of [['data','database'],['electron','cache/electron'],['appdata','cache/appdata']]) {
        plan(path.join(root,old),path.join(root,next));
    }
    for (const name of fs.readdirSync(path.join(root,'logs'))) {
        if (/^pdfutil(\..*)?\.log$/i.test(name)) {
            const dest = path.join(root,'logs',name.replace(/^pdfutil/i,'doctrans'));
            if (!stat(dest)) plan(path.join(root,'logs',name),dest);
        }
    }
    for (const move of moves) move();
    for (const dir of ['license','storage','database','cache/electron','cache/appdata']) ensure(path.join(root,dir));
}

const marker = '.doctrans-session';
function newSession(root) {
    const temp = path.join(root,'temp');
    const current = fs.mkdtempSync(path.join(temp,'session-'));
    fs.writeFileSync(path.join(current,marker),'DocTrans');
    return current;
}

async function cleanSessions(root, current) {
    const temp = path.join(root,'temp');
    for (const name of await fs.promises.readdir(temp)) {
        const dir = path.join(temp,name);
        if (!/^session-[a-zA-Z0-9]{6}$/.test(name) || dir === current) continue;
        const item = stat(dir);
        if (!item?.isDirectory() || Date.now()-item.mtimeMs < 7*86400000) continue;
        const flag = path.join(dir,marker);
        if (stat(flag)?.isFile() && fs.readFileSync(flag,'utf8') === 'DocTrans') {
            await fs.promises.rm(dir,{recursive:true,force:true});
        }
    }
}

const required = [
    'runtime/jdk/bin/java.exe','runtime/python/msvcp140.dll','runtime/python/python.exe','runtime/python/python310.dll',
    'runtime/ghostscript/bin/gswin64c.exe','runtime/poppler/Library/bin/pdftoppm.exe',
    'runtime/libreoffice/program/soffice.exe','resources/doctrans-admin.jar',
    'resources/scripts/rapidocr_wrapper.py','resources/scripts/rapidocr_service.py',
    ...['ch_PP-OCRv6_medium_det_infer.onnx','ch_PP-OCRv6_medium_rec_infer.onnx',
        'ch_ppocr_mobile_v2.0_cls_infer.onnx','ppocr_keys_v6.txt'].map(name=>'resources/models/rapidocr/'+name)
];
function checkRuntime(base) {
    const missing = required.filter(name=>{
        const file = path.join(base,name);
        try {
            const info = fs.statSync(file);
            return !info.isFile() || !info.size || (info.size < 1024 &&
                fs.readFileSync(file,'utf8').startsWith('version https://git-lfs.github.com/spec/'));
        } catch { return true; }
    });
    if (missing.length) throw new Error('运行文件缺失或不可读，请使用完整安装包重新安装。\n'+missing.join('\n'));
}
module.exports = {prepareData,newSession,cleanSessions,checkRuntime,required};
