'use strict';
const fs = require('node:fs');
const path = require('node:path');
const { spawn } = require('node:child_process');
const root = path.resolve(__dirname, '..');
const dist = path.join(root, 'dist');
const payload = path.join(dist, 'win-unpacked');

function manifest(folder, stats = {files:0}) {
    const entries = [];
    function enumerate(dir) {
        for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
            const full = path.join(dir, entry.name);
            const relative = path.relative(folder, full).split(path.sep).join('\\');
            if (/^license-private.*\.txt$/i.test(entry.name) || entry.isSymbolicLink() || /["\r\n]/.test(relative) ||
                /^(data(\\|$)|Uninstall\.exe$)/i.test(relative)) {
                throw new Error('Unexpected packaged path: ' + relative);
            }
            if (entry.isDirectory()) enumerate(full);
            else stats.files++;
            entries.push({ relative, directory: entry.isDirectory() });
        }
    }
    enumerate(folder);
    return entries.map(({relative, directory}) => {
        const name = relative.replaceAll('$', () => '$$');
        return (directory ? 'RMDir' : 'Delete') + ' "$INSTDIR\\' + name + '"';
    }).join('\r\n');
}

async function build(mode = 'release') {
    if (!['release','fast','portable'].includes(mode)) throw new Error('Expected release, fast or portable');
    console.log('[1/3] 检查 win-unpacked 和运行库');
    const version = require('../package.json').version;
    if (!/^\d+\.\d+\.\d+$/.test(version)) throw new Error('Invalid version');
    for (const file of ['DocTrans.exe', 'resources/doctrans-admin.jar', 'resources/app.asar',
        'resources/models/rapidocr/ch_PP-OCRv6_medium_rec_infer.onnx', 'resources/scripts/rapidocr_wrapper.py',
        'runtime/python/python.exe', 'runtime/python/msvcp140.dll', 'runtime/jdk/bin/java.exe',
        'runtime/ghostscript/bin/gswin64c.exe', 'runtime/poppler/Library/bin/pdftoppm.exe',
        'runtime/libreoffice/program/soffice.exe']) {
        if (fs.statSync(path.join(payload, file)).size < 1024) throw new Error('Invalid payload: ' + file);
    }
    require('../src/desktop-runtime.cjs').checkRuntime(payload);
    await require('./refresh-startup.cjs').embedKey();
    const stats = {files:0};
    const removal = manifest(payload, stats);
    if (mode === 'portable') {
        const archive = path.join(dist, 'DocTrans-Portable-' + version + '.zip');
        const temp = archive + '.' + process.pid + '.tmp';
        const tool = require('7zip-bin').path7za;
        try {
            await monitor(tool, ['a','-tzip','-mx=1','-bsp1','-bb0','-y',temp,'.'], payload, process.env, '绿色 ZIP');
            console.log('[3/3] 验证 ZIP 完整性');
            await monitor(tool, ['t','-bsp1',temp], payload, process.env, '校验 ZIP', 0, 3);
            fs.renameSync(temp, archive);
        } finally { fs.rmSync(temp, {force:true}); }
        return archive;
    }
    fs.writeFileSync(path.join(dist, 'remove-files.nsh'), '\uFEFF' + removal);
    if (!fs.readFileSync(path.join(root,'installer.nsh'), 'utf8').includes('${OUTPUT_NAME}')) {
        throw new Error('请同步更新 installer.nsh 后重试');
    }
    const installed = path.join(process.env['ProgramFiles(x86)'] || '', 'NSIS', 'makensis.exe');
    let compiler = installed;
    const env = {...process.env};
    if (!fs.existsSync(installed)) {
        // Same pinned compiler and SHA-512 as electron-builder 24.13.3.
        const {getBinFromUrl} = require('app-builder-lib/out/binDownload');
        env.NSISDIR = await getBinFromUrl('nsis', '3.0.4.1',
            'VKMiizYdmNdJOWpRGz4trl4lD++BvYP2irAXpMilheUP0pc93iKlWAoP843Vlraj8YG19CVn0j+dCo/hURz9+Q==');
        compiler = path.join(env.NSISDIR, 'Bin', 'makensis.exe');
    }
    const fast = mode === 'fast';
    const args = ['-V4','-INPUTCHARSET','UTF8','-DVERSION=' + version];
    if (process.platform === 'win32') args.push('-OUTPUTCHARSET','UTF8');
    if (fast) args.push('-DFAST');
    const output = path.join(dist, 'DocTrans-Setup-' + (fast ? 'Fast-' : '') + version + '.exe');
    const temp = output + '.' + process.pid + '.tmp.exe';
    args.push('-DOUTPUT_NAME=' + path.basename(temp));
    const switches = process.platform === 'win32' ? args.map(arg => arg.replace(/^-/, '/')) : args;
    try {
        await monitor(compiler, [...switches,'installer.nsh'], root, env, fast ? '快速 zlib' : '正式 LZMA', stats.files);
        fs.renameSync(temp, output);
    } finally { fs.rmSync(temp, {force:true}); }
    return output;
}

function monitor(command, args, cwd, env, label, total = 0, stage = 2) {
    return new Promise((resolve, reject) => {
        const child = spawn(command, args, {cwd,env,stdio:['ignore','pipe','inherit']});
        const start = Date.now();
        let count = 0, buffer = '', tail = '', progress = '准备中', last = 0;
        function report(force = false) {
            const now = Date.now();
            if (!force && now - last < (process.stdout.isTTY ? 500 : 10000)) return;
            last = now;
            const text = '[' + stage + '/3] ' + label + '  ' + progress + '  已用 ' + Math.floor((now-start)/1000) + ' 秒';
            if (process.stdout.isTTY) process.stdout.write('\r\x1b[K' + text);
            else console.log(text);
        }
        report();
        const clock = setInterval(report, 2000);
        child.stdout.setEncoding('utf8');
        child.stdout.on('data', chunk => {
            tail = (tail + chunk).slice(-1800);
            if (!total) {
                const matches = (buffer + chunk).match(/\d{1,3}%/g);
                if (matches) progress = matches.at(-1);
                buffer = (buffer + chunk).slice(-3);
            } else {
                const lines = (buffer + chunk).split(/[\r\n]+/);
                buffer = lines.pop();
                for (const line of lines) {
                    if (/^File: "/.test(line)) {
                        count++;
                        progress = Math.min(100, Math.floor(100*count/total)) + '% 文件 ' + count + '/' + total;
                    } else if (/writing output/i.test(line)) {
                        report(true);
                        if (process.stdout.isTTY) console.log();
                        stage = 3;
                        progress = '写入安装包';
                    }
                }
            }
            report();
        });
        child.once('error', reject);
        child.once('close', code => {
            clearInterval(clock);
            if (code === 0) progress = '100% 完成';
            report(true);
            if (process.stdout.isTTY) console.log();
            if (code !== 0) return reject(new Error(label + ' 失败 (' + code + ')\n' + tail));
            resolve();
        });
    });
}

if (require.main === module) build(process.argv[2]).then(file => {
    console.log('[完成] ' + file + ' (' + (fs.statSync(file).size/1048576).toFixed(1) + ' MiB)');
}).catch(error => {
    console.error(error.message);
    process.exitCode = 1;
});
module.exports = {manifest, build};
