import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs/promises'
import ts from 'typescript'
const code=ts.transpileModule(await fs.readFile(new URL('../src/scanCompression.ts',import.meta.url),'utf8'),{compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.ES2022}}).outputText
const {scanProfiles,validScanInfo,validScanResult,scanSavedPercent,dpiRange}=await import('data:text/javascript;base64,'+Buffer.from(code).toString('base64'))
const info={Version:'a'.repeat(64),SourceBytes:1000000,Pages:2,Images:2,MinDPI:200,MaxDPI:360}
const saved={Saved:true,Cancelled:false,MeasuredCandidate:true,SourceBytes:1000000,OutputBytes:550000,Pages:2,ChangedImages:1,ChangedPages:1,BeforeMinDPI:200,BeforeMaxDPI:360,AfterMinDPI:200,AfterMaxDPI:300,Dir:'临时结果',FileName:'scan-compressed.pdf',Message:'已保存'}
test('valid preflight and distinct explicitly lossy profiles',()=>{
 assert.equal(validScanInfo(info),true)
 for(const patch of [{Version:'invalid'},{Images:3},{Pages:201},{MinDPI:0},{MaxDPI:Infinity},{SourceBytes:1.5},{SourceBytes:129*1024*1024}])assert.equal(validScanInfo({...info,...patch}),false)
 assert.deepEqual(scanProfiles.map(p=>[p.id,p.dpi,p.quality]),[['clear',300,92],['balanced',200,85],['compact',150,76]])
})
test('saved results require actual smaller output + known page count and bounded DPI',()=>{
 assert.equal(validScanResult(saved,info),true)
 assert.equal(scanSavedPercent(saved),'45.0%')
 for(const patch of [{OutputBytes:1000000},{OutputBytes:0},{Pages:1},{SourceBytes:1},{AfterMaxDPI:400},{FileName:'source.pdf'},{Dir:''},{ChangedImages:0},{ChangedPages:3},{MeasuredCandidate:false},{Cancelled:true}])assert.equal(validScanResult({...saved,...patch},info),false)
 assert.equal(dpiRange(299.995,300),'300.0 DPI')
})
test('no-gain and canceled picker cannot masquerade as saved output',()=>{
 const never={...saved,Saved:false,Dir:'',FileName:'',MeasuredCandidate:false,OutputBytes:0,ChangedImages:0,ChangedPages:0}
 assert.equal(validScanResult(never,info),true);assert.equal(scanSavedPercent(never),'未保留副本')
 assert.equal(validScanResult({...never,MeasuredCandidate:true,OutputBytes:1010000},info),true)
 assert.equal(validScanResult({...never,MeasuredCandidate:true,OutputBytes:900000},info),false)
 assert.equal(validScanResult({...never,OutputBytes:900000},info),false)
 assert.equal(validScanResult({...never,Cancelled:true},info),true)
 assert.equal(validScanResult({...never,Cancelled:true,Dir:'fake'},info),false)
})
