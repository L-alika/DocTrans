'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const {replaceArchive, preview} = require('../electron-app/scripts/refresh-startup.cjs');

test('retry a temporary Windows EPERM, without deleting the destination', async () => {
    let attempts = 0;
    const waits = [];
    await replaceArchive('new', 'previous', async (src, dst) => {
        assert.equal(src, 'new');
        assert.equal(dst, 'previous');
        if (++attempts < 3) throw Object.assign(new Error('busy'),{code:'EPERM'});
    }, ms => waits.push(ms));
    assert.deepEqual(waits, [250, 500]);
});

test('stop on persistent locks and do not retry unrelated failures', async () => {
    for (const code of ['EBUSY','EACCES','ENOENT']) {
        let attempts = 0;
        await assert.rejects(replaceArchive('new','old',async () => {
            attempts++;
            throw Object.assign(new Error(code),{code});
        },()=>{}),{code});
        assert.equal(attempts, code === 'ENOENT' ? 1 : 5);
    }
});

test('preview uses new ASAR with its own settings and leaves original runtime and data intact', t => {
    const dist = fs.mkdtempSync(path.join(require('node:os').tmpdir(),'DocTrans 预览-'));
    t.after(()=>fs.rmSync(dist,{recursive:true,force:true}));
    const source = path.join(dist,'win-unpacked');
    for (const rel of ['locales','runtime','resources/scripts','resources/models','data']) {
        fs.mkdirSync(path.join(source,rel),{recursive:true});
    }
    for (const name of ['DocTrans.exe','resources/doctrans-admin.jar','resources/app.asar','runtime/test','data/secret']) {
        fs.writeFileSync(path.join(source,name),'original');
    }
    const archive = path.join(dist,'patch.asar');
    fs.writeFileSync(archive,'updated');
    const dir = preview(source,archive);
    assert.equal(fs.readFileSync(path.join(dir,'resources/app.asar'),'utf8'),'updated');
    assert.equal(fs.readFileSync(path.join(source,'resources/app.asar'),'utf8'),'original');
    assert.equal(fs.readFileSync(path.join(dir,'runtime/test'),'utf8'),'original');
    assert.equal(fs.existsSync(path.join(dir,'data')),false);
    assert.equal(fs.readFileSync(path.join(source,'data/secret'),'utf8'),'original');
});

test('only a canonical SPKI P-256 public key can be embedded', t => {
    const {readPublicKey} = require('../electron-app/scripts/refresh-startup.cjs');
    const {generateKeyPairSync} = require('node:crypto');
    const dir = fs.mkdtempSync(path.join(require('node:os').tmpdir(),'public-key-'));
    t.after(()=>fs.rmSync(dir,{recursive:true,force:true}));
    const file = path.join(dir,'license-public.txt');
    assert.equal(readPublicKey(file), null);
    const pair = generateKeyPairSync('ec',{namedCurve:'prime256v1'});
    const key = pair.publicKey.export({format:'der',type:'spki'}).toString('base64');
    fs.writeFileSync(file, key+'\n');
    assert.equal(readPublicKey(file),key);
    fs.writeFileSync(file,pair.privateKey.export({format:'der',type:'pkcs8'}).toString('base64'));
    assert.throws(()=>readPublicKey(file),/P-256/);
});
