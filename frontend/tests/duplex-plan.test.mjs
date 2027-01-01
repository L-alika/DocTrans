import test from 'node:test'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import ts from 'typescript'
const source=await readFile(new URL('../src/duplexPlan.ts',import.meta.url),'utf8')
const {outputText}=ts.transpileModule(source,{compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.ESNext}})
const {planDuplex}=await import('data:text/javascript;base64,'+Buffer.from(outputText).toString('base64'))
const ids=x=>x.items.map(p=>[p.side,p.page])
test('same, reverse, swapped and odd-tail mapping preserves every page once',()=>{
 assert.deepEqual(ids(planDuplex([3,3],1,'same')),[[1,1],[2,1],[1,2],[2,2],[1,3],[2,3]])
 assert.deepEqual(ids(planDuplex([4,3],1,'reverse')),[[1,1],[2,3],[1,2],[2,2],[1,3],[2,1],[1,4]])
 assert.deepEqual(ids(planDuplex([2,3],2,'reverse')),[[2,1],[1,2],[2,2],[1,1],[2,3]])
 assert.ok(planDuplex([4,3],1,'same').tail)
 assert.ok(!planDuplex([4,4],1,'reverse').tail)
})
test('no inferred direction, front, missing back, or invalid page count',()=>{
 for(const args of [[[2,2],0,'same'],[[2,2],1,''],[[2,3],1,'same'],[[4,2],1,'same'],[[1000,999],1,'same'],[[1,0],1,'same']]){
  const p=planDuplex(...args);assert.ok(p.problem);assert.equal(p.items.length,0)
 }
})
