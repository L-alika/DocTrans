// Run from frontend: node --test tests/conversion-desk.test.mjs
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import ts from 'typescript'
const source = await readFile(new URL('../src/conversionDesk.ts', import.meta.url), 'utf8')
const { outputText } = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2022, module: ts.ModuleKind.ESNext } })
const { recommend, tools, leaf, imageProblem, checkImageBatch } = await import('data:text/javascript;base64,' + Buffer.from(outputText).toString('base64'))
const scan = ByKind => ({ Count: Object.values(ByKind).reduce((a,b)=>a+b,0), ByKind })
for (const [title, mode, kinds, expected] of [
  ['Office prioritizes native text','hd',{Office:2},'office'],
  ['archive Office still has an explicit export','archive',{Office:1},'office'],
  ['no batch, no suggested output','quick',{},undefined],
  ['single existing PDF opens editor','quick',{PDF:1},'pages'],
  ['multiple PDFs offer explicit merge','quick',{PDF:2},'merge'],
  ['images offer explicit PDF assembly','quick',{'图片':2},'images'],
  ['HD recognizes compatible mixed scans','hd',{PDF:1,'图片':2},'ocr'],
  ['archive checks scans before making derivatives','archive',{PDF:1,'图片':1},'qc'],
  ['no implied workflow for OFD input','archive',{OFD:1},undefined],
  ['mixed Office+PDF never silently drops files','quick',{Office:1,PDF:2},undefined]
]) test(title,()=>assert.equal(recommend(mode,scan(kinds)),expected))
test('grouped selector retains all fifteen actual desktop tools',()=>{
  assert.equal(new Set(tools.map(t=>t.id)).size,15)
  for(const id of ['images','pages','raster','merge','split','optimize','page-numbers','compare','text-review','process','ocr','ofd','office','qc','table'])assert.ok(tools.some(t=>t.id===id))
})
test('path label accepts Windows drive, UNC and POSIX paths',()=>{
  assert.equal(leaf('E:\\含 空格\\档案.JPG'),'档案.JPG')
  assert.equal(leaf('\\\\server\\share\\合同.pdf'),'合同.pdf')
  assert.equal(leaf('/tmp/临时/台账.xlsx'),'台账.xlsx')
})
test('JPG, JPEG and PNG accepted case-insensitively, TIFF/BMP/WebP and misleading suffix rejected',()=>{
  for(const name of ['a.jpg','b.JpEg','c.PNG'])assert.equal(imageProblem([{Path:name}]),'')
  for(const name of ['a.tif','a.tiff','a.bmp','a.webp','a.png.tmp'])assert.ok(imageProblem([{Path:name}]).includes(name))
})
test('detects wrong format after the first 100 (independent of displayed page)',async()=>{
  const offsets=[], good={Path:'X:/夹具/扫描.png'}
  const msg=await checkImageBatch(201,async start=>{
    offsets.push(start)
    return start===200?[{Path:'X:/夹具/第三页.tif'}]:Array(100).fill(good)
  },()=>true)
  assert.deepEqual(offsets,[0,100,200]);assert.ok(msg.includes('第三页.tif'))
})
test('missing rows / changed selection prevent write',async()=>{
  assert.ok(await checkImageBatch(2,async()=>[{Path:'a.png'}],()=>true))
  assert.ok(await checkImageBatch(1,async()=>[{Path:'a.png'}],()=>false))
  assert.equal(await checkImageBatch(1,async()=>[{Path:'a.png'}],()=>true),'')
})
