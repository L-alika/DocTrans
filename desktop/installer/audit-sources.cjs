// Maintainer-only audit of raw source texts, supplied separately, never executed.
// Nothing is fetched or copied into a distribution, even on success.
'use strict';
const fs=require('node:fs');
const path=require('node:path');
const {createHash}=require('node:crypto');
const {records}=require('../../docs/third-party/pdf-render/7309-sources.json');
const {sha}=require('./release.cjs');

function audit(root) {
    if (!root || !fs.lstatSync(root).isDirectory()) throw Error('Supply a directory of <id>.txt raw source texts');
    const failed=[];
    for (const row of records) {
        const file=path.join(root,row.id+'.txt');
        try {
            if (sha(file)!==(row.sourceSHA256 || row.sha256)) throw Error('source digest mismatch');
            if (row.firstLines) {
                const bytes=fs.readFileSync(file);
                let end=0;
                for (let i=0;i<row.firstLines;i++) {
                    end=bytes.indexOf(10,end)+1;
                    if (!end) throw Error('truncated header');
                }
                if (createHash('sha256').update(bytes.subarray(0,end)).digest('hex')!==row.sha256)
                    throw Error('notice digest mismatch');
            }
        } catch (e) { failed.push(row.id+' '+e.message+' '+row.source); }
    }
    if (failed.length) throw Error(failed.join('\n'));
    return records.length;
}
if (require.main===module) try {
    console.log('Source texts matched: '+audit(process.argv[2])+'. Link inventory and redistribution review still required.');
} catch (e) {console.error(e.message);process.exitCode=1;}
module.exports={audit};
