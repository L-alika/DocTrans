import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs/promises'
import ts from 'typescript'
const load=async name=>ts.transpileModule(await fs.readFile(new URL('../src/'+name,import.meta.url),'utf8'),{compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.ES2022}}).outputText
const url=s=>'data:text/javascript;base64,'+Buffer.from(s).toString('base64')
const desk=url(await load('conversionDesk.ts'))
const {findTools,currentToolMatch,normalizeToolTerm}=await import(url((await load('toolDiscovery.ts')).replace(/(['"])\.\/conversionDesk\1/g,JSON.stringify(desk))))
const {tools}=await import(desk)
const ids=(q,t)=>findTools(q,t).map(x=>x.id)
test('Chinese intent and mixed Latin/Han terms locate real tools with stable relevance',()=>{
 for(const [query,first] of [['识别文字','ocr'],['双层ＰＤＦ','ocr'],['PDF加页码','page-numbers'],['页脚编号','page-numbers'],['图片转Ｅｘｃｅｌ','table'],['PDF转JPG','raster'],['旋转页面','pages'],['文件太大','optimize'],['压缩扫描件','optimize'],['Word 转 PDF','office'],['空白页检查','qc'],['双面扫描','merge'],['奇偶页交错','merge'],['PDF对照','compare']])assert.equal(ids(query)[0],first,query)
 assert.equal(normalizeToolTerm(' ＰＤＦ， 页码 '),'pdf页码')
 assert.deepEqual(ids('不存在的自动神奇功能'),[])
 assert.deepEqual(ids(''),tools.map(t=>t.id));assert.equal(new Set(ids('PDF')).size,ids('PDF').length)
})
test('new actual tools automatically searchable, not implicitly eligible',()=>{
 const next={id:'future-compare',title:'PDF 视觉比对',group:'PDF',detail:'显示左右版本差异',action:'开始比较'}
 assert.equal(ids('视觉比对',[...tools,next])[0],next.id)
 assert.equal(currentToolMatch(next.id,{Status:'done',Count:2,ByKind:{PDF:2}},[]).state,'unchecked')
})
const batch=(k,Count=Object.values(k).reduce((a,b)=>a+b,0),Status='done')=>({Count,Status,ByKind:k})
test('source compatibility distinguishes missing, preparing, mixed, single and multi files',()=>{
 assert.equal(currentToolMatch('ocr',undefined,[]).state,'unchecked')
 assert.equal(currentToolMatch('ocr',batch({PDF:1},1,'running'),[]).state,'unchecked')
 assert.equal(currentToolMatch('ocr',batch({},0),[]).state,'unchecked')
 for(const id of ['merge','compare','page-numbers','ocr','office','process','images','table','ofd','qc'])assert.equal(currentToolMatch(id,batch({PDF:1,Office:1}),[]).state,'mismatch',id)
 for(const id of ['pages','raster','split','optimize','page-numbers']){
  assert.equal(currentToolMatch(id,batch({PDF:1}),[]).state,'match')
  assert.equal(currentToolMatch(id,batch({PDF:2}),[]).state,'mismatch')
 }
 assert.equal(currentToolMatch('compare',batch({PDF:2}),[]).state,'match')
 assert.equal(currentToolMatch('compare',batch({PDF:3}),[]).state,'mismatch')
 assert.equal(currentToolMatch('merge',batch({PDF:2}),[]).state,'match')
 assert.equal(currentToolMatch('merge',batch({PDF:1}),[]).state,'mismatch')
 assert.equal(currentToolMatch('office',batch({Office:3}),[]).state,'match')
 assert.equal(currentToolMatch('ocr',batch({PDF:1,图片:2}),[]).state,'match')
})
test('image extensions guard visible invalid input; partial list does not assert full format preflight',()=>{
 assert.equal(currentToolMatch('images',batch({图片:2}),[{Path:'A.png'},{Path:'B.tiff'}]).state,'mismatch')
 assert.equal(currentToolMatch('images',batch({图片:2}),[{Path:'A.png'},{Path:'B.JPG'}]).state,'match')
 assert.match(currentToolMatch('images',batch({图片:101}),[{Path:'A.png'}]).detail,/核对|检查完整批次/)
 assert.match(currentToolMatch('office',batch({Office:1}),[]).detail,/组件/)
})

test('read-only text review finds explicit TXT intent and accepts only one PDF or OFD',()=>{
 assert.equal(ids('OFD文字导出')[0],'text-review')
 assert.equal(ids('PDF转TXT')[0],'text-review')
 assert.equal(currentToolMatch('text-review',batch({OFD:1}),[]).state,'match')
 assert.equal(currentToolMatch('text-review',batch({PDF:1}),[]).state,'match')
 assert.equal(currentToolMatch('text-review',batch({PDF:1,OFD:1}),[]).state,'mismatch')
})
