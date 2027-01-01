import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import ts from 'typescript'
const source = await readFile(new URL('../src/pageMove.ts', import.meta.url), 'utf8')
const { outputText } = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ESNext } })
const { planPageMove } = await import('data:text/javascript;base64,' + Buffer.from(outputText).toString('base64'))
const pages = Array.from({length: 36}, (_, i) => Object.freeze({ Page: i + 1, Turn: i % 4 * 90 }))
const ids = a => a.map(p => p.Page)
test('moves non-contiguous selection across thumbnail groups without dropping rotation', () => {
 const p = planPageMove(pages, [25, 2, 13], 'after', '32')
 assert.equal(p.ok, true)
 const exp = ids(pages).filter(x => ![2,13,25].includes(x))
 exp.splice(exp.indexOf(32)+1, 0, 2,13,25)
 assert.deepEqual(ids(p.pages), exp)
 assert.deepEqual(ids(p.pages.slice(p.start,p.start+p.count)), [2,13,25])
 assert.ok(p.pages.every(x => x === pages[x.Page-1]))
 assert.equal(p.changed, true)
})
test('respects current order after earlier moves, not original numbering or click order', () => {
 const prior = [pages[5],pages[3],pages[8],pages[1]]
 assert.deepEqual(ids(planPageMove(prior, [2,6], 'before', '9').pages), [4,6,2,9])
 assert.deepEqual(ids(prior),[6,4,9,2])
})
test('missing/deleted/selected anchors, empty/all selections, stale items, malformed numbers', () => {
 for(const [sel,pos,raw] of [
 [[], 'last',''], [ids(pages),'first',''], [[3,300], 'last',''], [[3],'before','3'],
 ...['','0','37','-1','1e1','2.5','0xA','9'.repeat(60)].map(raw=>[[3],'after',raw])
 ]) assert.equal(planPageMove(pages,sel,pos,raw).ok,false,JSON.stringify([sel,pos,raw]))
 assert.equal(planPageMove(pages.filter(x=>x.Page!==4),[2],'before','4').ok,false)
})
test('does not manufacture an undo step for no-op placement', () => {
 for(const [sel,pos,raw] of [[[1,2],'first',''],[[36],'last',''],[[3,4],'before','5'],[[3,4],'after','2']])
 assert.equal(planPageMove(pages,sel,pos,raw).changed,false)
})
test('every nontrivial subset of a previously reordered document preserves both relative orders', () => {
 const reordered=[pages[3],pages[0],pages[4],pages[5],pages[2],pages[1]]
 for(let mask=1;mask<63;mask++){
  const moving=reordered.filter((_,i)=>mask & (1<<i)),still=reordered.filter((_,i)=>!(mask & (1<<i)))
  for(const anchor of still)for(const mode of ['first','last','before','after']){
   const p=planPageMove(reordered,ids(moving).reverse(),mode,String(anchor.Page))
   const at=mode==='first'?0:mode==='last'?still.length:still.indexOf(anchor)+Number(mode==='after')
   assert.equal(p.start,at);assert.equal(p.count,moving.length)
   assert.deepEqual(p.pages,[...still.slice(0,at),...moving,...still.slice(at)])
  }
 }
})
