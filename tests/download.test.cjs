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

test('restores missing wheel, model pointers and fonts without touching local edits or index', t => {
  const {restoreAssets} = require('../electron-app/scripts/fetch-embedded.js');
  const path = require('node:path');
  const {execFileSync,spawnSync} = require('node:child_process');
  if (spawnSync('git',['lfs','version']).status !== 0) return t.skip('Git LFS unavailable');
  const dir = fs.mkdtempSync(path.join(require('node:os').tmpdir(),'assets-'));
  t.after(()=>fs.rmSync(dir,{recursive:true,force:true}));
  const git = (...args) => execFileSync('git',args,{cwd:dir,encoding:'utf8'}).trim();
  git('init','-q');
  git('lfs','install','--local','--skip-smudge');
  git('remote','add','origin',dir);
  const wheel = 'electron-app/deploy-package/sample.whl';
  const model = 'models/rapidocr/ch_PP-OCRv6_medium_det_infer.onnx';
  const font = 'electron-app/src/assets/fonts/Inter-Regular.ttf';
  const data = Buffer.alloc(2048,42);
  const digest = createHash('sha256').update(data).digest('hex');
  const pointer = 'version https://git-lfs.github.com/spec/v1\noid sha256:' + digest + '\nsize 2048\n';
  const put = (name, bytes) => {
    const file = path.join(dir,name);
    fs.mkdirSync(path.dirname(file),{recursive:true});
    fs.writeFileSync(file,bytes);
  };
  put('.git/lfs/objects/'+digest.slice(0,2)+'/'+digest.slice(2,4)+'/'+digest,data);
  for (const file of [wheel,model,font]) put(file,pointer);
  put('models/rapidocr/ppocr_keys_v6.txt','dictionary');
  git('add','.');
  git('-c','user.name=test','-c','user.email=test@example.com','commit','-qm','assets');
  git('rm','-q',wheel);
  fs.unlinkSync(path.join(dir,font));
  put('electron-app/src/assets/fonts/Inter-Bold.ttf','local');
  for (const name of ['Inter-Medium.ttf','Inter-SemiBold.ttf','MaterialSymbolsOutlined.ttf']) put('electron-app/src/assets/fonts/'+name,data);
  for (const name of ['ch_PP-OCRv6_medium_rec_infer.onnx','ch_ppocr_mobile_v2.0_cls_infer.onnx']) put('models/rapidocr/'+name,data);
  const index = git('write-tree');
  restoreAssets(dir);
  for (const name of [wheel,model,font]) assert.deepEqual(fs.readFileSync(path.join(dir,name)),data);
  assert.equal(git('write-tree'),index);
  assert.equal(fs.readFileSync(path.join(dir,'electron-app/src/assets/fonts/Inter-Bold.ttf'),'utf8'),'local');
});
