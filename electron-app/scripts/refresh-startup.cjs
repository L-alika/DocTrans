// Run from electron-app after fetching the matching fix. Never touch installed user data.
const fs = require('node:fs');
const path = require('node:path');
const {execFileSync, spawn} = require('node:child_process');
const {finished} = require('node:stream/promises');
const {setTimeout: delay} = require('node:timers/promises');
const root = path.resolve(__dirname, '..');
const dist = path.join(root, 'dist');
const payload = path.join(dist, 'win-unpacked');
const target = path.join(payload, 'resources', 'app.asar');
const files = ['main.js', 'src/backend-startup.cjs', 'src/license.html', 'src/index.html'];
const locked = error => ['EPERM', 'EACCES', 'EBUSY'].includes(error.code);

async function replaceArchive(source, destination, rename = fs.promises.rename, wait = delay) {
    for (let attempt = 0; ; attempt++) {
        try {
            await rename(source, destination);
            return;
        } catch (error) {
            if (!locked(error) || attempt === 4) throw error;
            await wait(250 * 2 ** attempt);
        }
    }
}

// Reuse the large runtime and model directories. Keep preview settings outside the distributable.
function preview(source, archive) {
    const dir = fs.mkdtempSync(path.join(path.dirname(source), 'preview-'));
    const resources = path.join(dir, 'resources');
    fs.mkdirSync(resources);
    for (const entry of fs.readdirSync(source, {withFileTypes:true})) {
        if (entry.isFile() && /\.(exe|dll|bin|pak|dat|json)$/i.test(entry.name)) {
            fs.copyFileSync(path.join(source, entry.name), path.join(dir, entry.name));
        }
    }
    for (const rel of ['locales', 'runtime', 'resources/scripts', 'resources/models']) {
        const from = path.resolve(source, rel);
        const to = path.join(dir, rel);
        try {
            fs.symlinkSync(from, to, 'junction');
        } catch (error) {
            if (!locked(error) && error.code !== 'ENOTSUP') throw error;
            fs.cpSync(from, to, {recursive:true});
        }
    }
    fs.copyFileSync(path.join(source, 'resources', 'doctrans-admin.jar'), path.join(resources, 'doctrans-admin.jar'));
    fs.copyFileSync(archive, path.join(resources, 'app.asar'));
    return dir;
}

async function refresh() {
    const asar = require('@electron/asar');
    const version = JSON.parse(asar.extractFile(target, 'package.json')).version;
    if (version !== '1.3.0') throw new Error('仅适用于 DocTrans 1.3.0');
    const dir = fs.mkdtempSync(path.join(dist, 'startup-'));
    const unpacked = path.join(dir, 'app');
    const archive = path.join(dir, 'app.asar');
    try {
        asar.extractAll(target, unpacked);
        fs.mkdirSync(path.join(unpacked, 'src'), {recursive:true});
        const git = args => execFileSync('git',args,{cwd:root});
        const ref = process.argv.includes('--fetched') ? git(['rev-parse','FETCH_HEAD']).toString().trim() : null;
        for (const file of files) {
            const data = ref ? git(['show',ref + ':electron-app/' + file]) : fs.readFileSync(path.join(root,file));
            fs.writeFileSync(path.join(unpacked,file), data);
        }
        // @electron/asar 3.4.1 returns the stream immediately after calling end().
        const stream = await asar.createPackage(unpacked, archive);
        if (stream) await finished(stream);
        for (const file of files) {
            if (!asar.extractFile(archive,file).equals(fs.readFileSync(path.join(unpacked,file)))) {
                throw new Error('打包校验失败 ' + file);
            }
        }
        asar.uncacheAll();
        if (!process.argv.includes('--preview')) {
            const backup = path.join(dist, 'app-before-startup-' + Date.now() + '.asar');
            fs.copyFileSync(target, backup, fs.constants.COPYFILE_EXCL);
            try {
                await replaceArchive(archive, target);
                console.log('已更新 win-unpacked，原文件备份在 ' + backup);
                return payload;
            } catch (error) {
                if (!locked(error)) throw error;
                console.warn('无法替换 app.asar，原包保持不变。改用独立测试目录。');
            }
        }
        const testDir = preview(payload, archive);
        console.log('仅更新测试副本，未修改 win-unpacked。启动文件 ' + path.join(testDir, 'DocTrans.exe'));
        console.log('测试日志 ' + path.join(testDir, 'data', 'logs', 'app.log'));
        return testDir;
    } finally {
        fs.rmSync(dir,{recursive:true,force:true,maxRetries:5,retryDelay:200});
    }
}

if (require.main === module) refresh().then(dir => {
    if (!process.argv.includes('--launch')) return;
    const child = spawn(path.join(dir, 'DocTrans.exe'), [], {cwd:dir, detached:true, stdio:'ignore'});
    child.once('error', error => { console.error(error.message); process.exitCode = 1; });
    child.unref();
}).catch(error => { console.error(error.message); process.exitCode = 1; });
module.exports = {replaceArchive, preview};
