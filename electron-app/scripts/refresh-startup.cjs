// Run from electron-app after fetching the matching fix. Never touch installed user data.
const fs = require('node:fs');
const path = require('node:path');
const {execFileSync} = require('node:child_process');
const asar = require('@electron/asar');
const root = path.resolve(__dirname, '..');
const dist = path.join(root, 'dist');
const target = path.join(dist, 'win-unpacked', 'resources', 'app.asar');
const files = ['main.js', 'src/backend-startup.cjs', 'src/license.html', 'src/index.html'];

async function refresh() {
    const version = JSON.parse(asar.extractFile(target, 'package.json')).version;
    if (version !== '1.3.0') throw new Error('仅适用于 DocTrans 1.3.0');
    const dir = fs.mkdtempSync(path.join(dist, 'startup-'));
    const unpacked = path.join(dir, 'app');
    const archive = path.join(dir, 'app.asar');
    try {
        asar.extractAll(target, unpacked);
        fs.mkdirSync(path.join(unpacked, "src"), {recursive:true});
        for (const file of files) {
            const data = process.argv[2] === '--fetched'
                ? execFileSync('git',['show','FETCH_HEAD:electron-app/' + file],{cwd: root})
                : fs.readFileSync(path.join(root,file));
            fs.writeFileSync(path.join(unpacked,file), data);
        }
        await asar.createPackage(unpacked, archive);
        for (const file of files) {
            if (!asar.extractFile(archive,file).equals(fs.readFileSync(path.join(unpacked,file)))) {
                throw new Error('打包校验失败 ' + file);
            }
        }
        const backup = path.join(dist, 'app-before-startup-' + Date.now() + '.asar');
        fs.copyFileSync(target, backup, fs.constants.COPYFILE_EXCL);
        fs.renameSync(archive, target);
        console.log('已更新 win-unpacked，原文件备份在 ' + backup);
    } finally { fs.rmSync(dir,{recursive:true,force:true}); }
}
refresh().catch(error => { console.error(error.message); process.exitCode = 1; });
