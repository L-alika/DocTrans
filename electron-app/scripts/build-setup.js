'use strict';
const fs = require('node:fs');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const root = path.resolve(__dirname, '..');
const dist = path.join(root, 'dist');
const payload = path.join(dist, 'win-unpacked');

function manifest(folder) {
    const entries = [];
    function enumerate(dir) {
        for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
            const full = path.join(dir, entry.name);
            const relative = path.relative(folder, full).split(path.sep).join('\\');
            if (entry.isSymbolicLink() || /["\r\n]/.test(relative) ||
                /^(data(\\|$)|Uninstall\.exe$)/i.test(relative)) {
                throw new Error('Unexpected packaged path: ' + relative);
            }
            if (entry.isDirectory()) enumerate(full);
            entries.push({ relative, directory: entry.isDirectory() });
        }
    }
    enumerate(folder);
    return entries.map(({relative, directory}) => {
        const name = relative.replaceAll('$', () => '$$');
        return (directory ? 'RMDir' : 'Delete') + ' "$INSTDIR\\' + name + '"';
    }).join('\r\n');
}

async function build() {
    const version = require('../package.json').version;
    if (!/^\d+\.\d+\.\d+$/.test(version)) throw new Error('Invalid version');
    for (const file of ['DocTrans.exe', 'resources/doctrans-admin.jar', 'resources/app.asar',
        'resources/models/rapidocr/ch_PP-OCRv6_medium_rec_infer.onnx', 'resources/scripts/rapidocr_wrapper.py',
        'runtime/python/python.exe', 'runtime/python/msvcp140.dll', 'runtime/jdk/bin/java.exe',
        'runtime/ghostscript/bin/gswin64c.exe', 'runtime/poppler/Library/bin/pdftoppm.exe',
        'runtime/libreoffice/program/soffice.exe']) {
        if (fs.statSync(path.join(payload, file)).size < 1024) throw new Error('Invalid payload: ' + file);
    }
    fs.writeFileSync(path.join(dist, 'remove-files.nsh'), '\uFEFF' + manifest(payload));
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
    execFileSync(compiler, ['/INPUTCHARSET', 'UTF8', '/DVERSION=' + version, 'installer.nsh'],
        {cwd: root, stdio:'inherit', env});
}
if (require.main === module) build().catch(error => {
    console.error(error.message);
    process.exitCode = 1;
});
module.exports = {manifest};
