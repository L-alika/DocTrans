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
