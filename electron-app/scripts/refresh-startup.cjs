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
const files = ['main.js', 'src/backend-startup.cjs', 'src/desktop-runtime.cjs', 'src/license.html', 'src/login.html', 'src/access.css', 'src/loading.html', 'preload.js', 'src/home.css', 'src/studio.css', 'src/conversion-client.js', 'src/index.html'];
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

function readPublicKey(file) {
    if (!fs.existsSync(file)) return null;
    const value = fs.readFileSync(file, 'utf8').replace(/\s/g, '');
    const crypto = require('node:crypto');
    try {
        const key = crypto.createPublicKey({key:Buffer.from(value, 'base64'), type:'spki', format:'der'});
        if (key.asymmetricKeyType === 'ec' && key.asymmetricKeyDetails.namedCurve === 'prime256v1'
            && key.export({type:'spki',format:'der'}).toString('base64') === value) return value;
    } catch {}
    throw new Error('license-public.txt 不是有效的 P-256 公钥，已停止打包。请检查原始公钥文件，切勿填入私钥。');
}

async function refresh(packOnly = false) {
    const entries = execFileSync(path.join(payload,'runtime/jdk/bin/jar.exe'),
        ['tf', path.join(payload,'resources/doctrans-admin.jar')], {encoding:'utf8', windowsHide:true});
    if (!entries.split(/\r?\n/).includes('BOOT-INF/classes/doctrans-layout-v2.properties')) {
        throw new Error('后端不支持新版目录，请在项目根目录执行 mvn clean package -DskipTests，再在 electron-app 执行 npm run build:win');
    }
    const asar = require('@electron/asar');
    if (packOnly && !asar.extractFile(target,'main.js').toString().includes('desktop.prepareData(dataRoot)')) {
        throw new Error('桌面端仍使用旧目录，请在 electron-app 执行 npm run build:win');
    }
    if (packOnly) {
        for (const file of files) {
            let same = false;
            try {
                same = asar.extractFile(target, file).equals(fs.readFileSync(path.join(root, file)));
            } catch (error) {
                throw new Error('无法校验 ' + file + '，请运行 npm run build:win。' + error.message);
            }
            if (!same) throw new Error('程序目录中的 ' + file + ' 已过期，请运行 npm run build:win');
        }
    }
    const publicKey = readPublicKey(path.resolve(root, '../tools/license-generator/license-public.txt'));
    if (!publicKey) {
        console.warn('未找到本地发码公钥，若客户端未另行配置公钥，授权码将无法验证。');

    }
    const version = JSON.parse(asar.extractFile(target, 'package.json')).version;
    if (version !== require('../package.json').version) throw new Error('程序目录与当前项目版本不匹配');
    if (packOnly && !publicKey) return;
    if (packOnly) {
        if (!asar.extractFile(target,'main.js').toString().includes('env.PDFUTIL_LICENSE_PUBLIC_KEY')) {
            throw new Error('现有程序目录不支持内嵌公钥，请先运行 node scripts/refresh-startup.cjs');
        }
        if (asar.listPackage(target).some(name => path.basename(name) === 'license-public.txt') &&
            asar.extractFile(target, 'license-public.txt').toString() === publicKey) return;
    }
    const dir = fs.mkdtempSync(path.join(dist, 'startup-'));
    const unpacked = path.join(dir, 'app');
    const archive = path.join(dir, 'app.asar');
    try {
        asar.extractAll(target, unpacked);
        fs.mkdirSync(path.join(unpacked, 'src'), {recursive:true});
        const git = args => execFileSync('git',args,{cwd:root});
        const ref = process.argv.includes('--fetched') ? git(['rev-parse','FETCH_HEAD']).toString().trim() : null;
        const updates = packOnly ? [] : [...files];
        for (const file of updates) {
            const data = ref ? git(['show',ref + ':electron-app/' + file]) : fs.readFileSync(path.join(root,file));
            fs.writeFileSync(path.join(unpacked,file), data);
        }
        if (publicKey) {
            const dest = path.join(unpacked,'license-public.txt');
            if (fs.existsSync(dest) && readPublicKey(dest) !== publicKey) {
                throw new Error('原包与本地公钥不同，已停止替换。请核对原密钥。');
            }
            fs.writeFileSync(dest, publicKey);
            updates.push('license-public.txt');
        }
        // @electron/asar 3.4.1 returns the stream immediately after calling end().
        const stream = await asar.createPackage(unpacked, archive);
        if (stream) await finished(stream);
        for (const file of updates) {
            if (!asar.extractFile(archive,file).equals(fs.readFileSync(path.join(unpacked,file)))) {
                throw new Error('打包校验失败 ' + file);
            }
        }
        asar.uncacheAll();
        if (publicKey) console.log('已嵌入并校验授权公钥');
        if (packOnly || !process.argv.includes('--preview')) {
            const backup = path.join(dist, 'app-before-startup-' + Date.now() + '.asar');
            fs.copyFileSync(target, backup, fs.constants.COPYFILE_EXCL);
            try {
                await replaceArchive(archive, target);
                console.log('已更新 win-unpacked，原文件备份在 ' + backup);
                return payload;
            } catch (error) {
                if (packOnly || !locked(error)) throw error;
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
module.exports = {replaceArchive, preview, readPublicKey, embedKey: () => refresh(true)};
