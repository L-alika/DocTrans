const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const {createHash} = require('node:crypto');
const {fetchArtifact} = require('../electron-app/scripts/fetch-embedded.js');

test('JDK retries across origins, resumes, rejects corruption and reuses verified cache', async t => {
  const dir = fs.mkdtempSync(require('node:path').join(require('node:os').tmpdir(), 'doc-'));
  t.after(() => fs.rmSync(dir, {recursive:true, force:true}));
  const artifact = {file:'jdk.zip', label:'jdk', magic:'zip', minBytes:2,
    direct:'https://direct.test', url:'https://api.test',
    sha256:createHash('sha256').update('PKok').digest('hex')};
  let calls = 0;
  const run = (_, args) => {
    const part = args[args.indexOf('-o')+1];
    calls++;
    assert.equal(args.includes('-C'), calls === 2);
    assert.equal(args.at(-1), calls === 2 ? artifact.url : artifact.direct);
    if (calls === 1) fs.writeFileSync(part, 'PK');
    else if (calls === 2) fs.appendFileSync(part, 'bad');
    else fs.writeFileSync(part, 'PKok');
    return {status:calls === 1 ? 56 : 0};
  };
  for (let i=0;i<2;i++) await fetchArtifact(artifact, false, run, async()=>{}, dir);
  assert.equal(calls, 3);
});

test('Office keeps verified legacy cache and retries a 500 on a mirror', async t => {
  const dir = fs.mkdtempSync(require('node:path').join(require('node:os').tmpdir(), 'office-'));
  t.after(() => fs.rmSync(dir, {recursive:true, force:true}));
  const digest = data => createHash('sha256').update(data).digest('hex');
  const old = Buffer.from('d0cf11e000', 'hex');
  const current = Buffer.from('d0cf11e001', 'hex');
  const target = require('node:path').join(dir, 'office.msi');
  const artifact = {file:'office.msi', label:'Office', magic:'msi', minBytes:4,
    url:'https://primary.test', mirrors:['https://mirror.test'],
    sha256:digest(current), legacySha256:digest(old)};
  const calls = [];
  const run = (_, args) => {
    calls.push(args.at(-1));
    if (calls.length === 1) return {status:22};
    fs.writeFileSync(args[args.indexOf('-o')+1], current);
    return {status:0};
  };
  const fetch = () => fetchArtifact(artifact, false, run, async()=>{}, dir);
  fs.writeFileSync(target, old);
  await fetch();
  assert.equal(calls.length, 0);
  fs.appendFileSync(target, 'corrupt');
  await fetch();
  await fetch();
  assert.deepEqual(calls, [artifact.url, artifact.mirrors[0]]);
  assert.deepEqual(fs.readFileSync(target), current);
});

test('extracts only portable NSIS-capable tools and reuses them offline', async t => {
  const {ensure7z} = require('../electron-app/scripts/fetch-embedded.js');
  const path = require('node:path');
  const dir = fs.mkdtempSync(path.join(require('node:os').tmpdir(), '测试 tools-'));
  t.after(() => fs.rmSync(dir, {recursive:true, force:true}));
  let downloads = 0;
  const run = (exe, args) => {
    if (exe !== 'msiexec.exe') return {status:0, stdout:exe.startsWith(dir) ? 'NSIS' : 'zip'};
    assert.equal(args[0], '/a');
    const target = path.join(args[2].slice('TARGETDIR='.length), '7-Zip');
    fs.mkdirSync(target);
    for (const file of ['7z.exe','7z.dll','extra']) fs.writeFileSync(path.join(target,file), 'fixture');
    return {status:0};
  };
  const fetch = async () => { downloads++; };
  const local = await ensure7z(dir, run, fetch);
  assert.equal(await ensure7z(dir, run, fetch), local);
  assert.equal(downloads, 1);
  assert.deepEqual(fs.readdirSync(path.dirname(local)).sort(), ['7z.dll','7z.exe']);
  assert.deepEqual(fs.readdirSync(dir), ['tools']);
  assert.equal(await ensure7z(dir, () => ({status:0,stdout:'NSIS'}), fetch), local);
});
