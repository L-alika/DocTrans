import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import ts from 'typescript'
const text=await readFile(new URL('../src/pdfComparison.ts',import.meta.url),'utf8')
const {outputText}=ts.transpileModule(text,{compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.ESNext}})
const {comparePercent,validComparisonReport,validComparisonPreview}=await import('data:text/javascript;base64,'+Buffer.from(outputText).toString('base64'))
const row={Position:1,Status:'same',Base:null,Candidate:null,DPI:144,Compared:true,ChangedPixels:0,ComparedPixels:1000,GeometryChanged:false,Limited:false,Note:''}
const report={Version:'a'.repeat(64),BaseName:'A',CandidateName:'B',BasePages:2,CandidatePages:2,TotalPositions:2,Start:1,End:1,NextStart:2,Rows:[row],Warnings:[],StopReason:'partial'}
const picture={Version:report.Version,Row:row,BasePNG:'fixture',CandidatePNG:'fixture',DifferencePNG:'fixture',PreviewLongEdge:800}
test('bounded report must have contiguous requested positions and explicit continuation',()=>{
 assert.equal(validComparisonReport(report,1),true);assert.equal(validComparisonReport({...report,NextStart:0},1),false)
 assert.equal(validComparisonReport({...report,Rows:[{...row,Position:7}]},1),false);assert.equal(validComparisonReport(report,1,'b'.repeat(64)),false)
 assert.equal(validComparisonReport({...report,Rows:[{...row,Compared:false}]},1),false)
})
test('an old or incomplete preview cannot be displayed under another result',()=>{
 assert.equal(validComparisonPreview(picture,report,row),true);assert.equal(validComparisonPreview({...picture,Version:'b'.repeat(64)},report,row),false)
 assert.equal(validComparisonPreview({...picture,Row:{...row,Position:2}},report,row),false);assert.equal(validComparisonPreview({...picture,Row:{...row,ChangedPixels:1}},report,row),false)
 assert.equal(validComparisonPreview({...picture,CandidatePNG:''},report,row),false);assert.equal(validComparisonPreview({...picture,PreviewLongEdge:1401},report,row),false)
 assert.equal(validComparisonPreview({...picture,BasePNG:'x'.repeat(10*1024*1024)},report,row),false)
})
test('do not round a one-pixel variation to no differences or missing page to zero percent',()=>{
 assert.match(comparePercent({...row,ChangedPixels:1,ComparedPixels:1000000}),/^<0.001%/)
 assert.equal(comparePercent({...row,Compared:false,ComparedPixels:0}),'未比对像素')
})
