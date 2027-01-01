import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs/promises'
import ts from 'typescript'
const code=ts.transpileModule(await fs.readFile(new URL('../src/taskDelivery.ts',import.meta.url),'utf8'),{compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.ES2022}}).outputText
const {validDeliveryReview,validDeliveryReceipt}=await import('data:text/javascript;base64,'+Buffer.from(code).toString('base64'))
const review={Version:'a'.repeat(64),CheckedAt:'2027-01-01T12:00:00+08:00',Inputs:4,Succeeded:1,Failed:1,Pending:1,Running:0,Skipped:1,Products:2,Matching:1,Missing:0,Changed:1,Unverified:0,Unknown:0,Unresolved:1,SourceIssues:1,Issues:[{Name:'样本',State:'已改变'}]}
test('delivery counts partition source and distinct artifact records',()=>{
 assert.equal(validDeliveryReview(review),true)
 for(const v of [{Products:3},{Inputs:5},{Missing:-1},{Matching:1.5},{SourceIssues:5},{Version:'wrong'},{Issues:null},{Inputs:0},{Unknown:Infinity}])assert.equal(validDeliveryReview({...review,...v}),false)
})
test('actual saved rows, pinned version and canceled receipt cannot be misreported',()=>{
 const receipt={Cancelled:false,Path:'C:\\synthetic\\交付.csv',Rows:7,Review:{...review,CheckedAt:'2027-01-01T12:01:00+08:00'}}
 assert.equal(validDeliveryReceipt(receipt,review),true)
 for(const v of [{Rows:6},{Path:''},{Path:'unsafe.exe'},{Cancelled:true},{Review:{...review,Version:'b'.repeat(64)}}])assert.equal(validDeliveryReceipt({...receipt,...v},review),false)
 assert.equal(validDeliveryReceipt({Cancelled:true,Path:'',Rows:0,Review:{}},review),true)
})
