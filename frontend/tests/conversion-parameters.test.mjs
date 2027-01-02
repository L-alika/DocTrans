import test from 'node:test'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import ts from 'typescript'
const source=await readFile(new URL('../src/conversionParameters.ts',import.meta.url),'utf8')
const {outputText}=ts.transpileModule(source,{compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.ESNext}})
const {checkImage,checkQc,qcDefaults,queueInput}=await import('data:text/javascript;base64,'+Buffer.from(outputText).toString('base64'))
const image={Format:'keep',Quality:92,Scale:100,MaxWidth:0,MaxHeight:0,DPI:0,Trim:false,Enhance:false,Gray:false}

test('image numeric drafts: required fields block, optional blanks mean unbounded; do not mutate the draft',()=>{
  for(const [key,values] of Object.entries({Quality:['',0,101,8.5,NaN],Scale:['',0,9,101,80.5],MaxWidth:[-1,16385,1.4,NaN],MaxHeight:[-1,16385,NaN]})){
    for(const value of values)assert.deepEqual(checkImage({...image,[key]:value}).issue.fields,[key])
  }
  const draft={...image,Scale:93,MaxWidth:'',MaxHeight:'',Path:'must not be stored'}
  assert.deepEqual(checkImage(draft).value,{...image,Scale:93})
  assert.equal(draft.MaxWidth,'')
  for(const opt of [{Quality:1,Scale:10,MaxHeight:16384},{Quality:100,MaxWidth:16384,Gray:true}])
    assert.deepEqual(checkImage({...image,...opt}).value,{...image,...opt})
})
test('QC: reject bad units/ranges and check both ends of threshold pairs against effective native defaults',()=>{
  const qc=opts=>checkQc({...qcDefaults,...opts})
  for(const [field,values] of Object.entries({DpiWarn:['',2401,200.5],DpiFail:[-1,2401],BlankPercent:[-0.1,Infinity],NearBlankPercent:[101],BlurWarn:[-1,NaN],BlurFail:[-1],MaxPages:['',10001,0.5]}))
    for(const value of values)assert.deepEqual(qc({[field]:value}).issue.fields,[field])
  for(const [opt,fields] of [[{DpiWarn:0,DpiFail:201},['DpiFail','DpiWarn']],[{BlankPercent:2,NearBlankPercent:0},['BlankPercent','NearBlankPercent']],[{BlurWarn:99,BlurFail:0},['BlurFail','BlurWarn']]])
    assert.deepEqual(qc(opt).issue.fields,fields)
  const zero=Object.fromEntries(Object.keys(qcDefaults).map(key=>[key,0]))
  assert.deepEqual(checkQc({...zero,outputDir:'must not be stored'}).value,zero)
  const edge={DpiFail:2400,DpiWarn:2400,BlankPercent:0.125,NearBlankPercent:0.125,BlurWarn:100.25,BlurFail:100.25,MaxPages:10000}
  assert.deepEqual(checkQc(edge).value,edge)
})
test('typed queue requests carry only the selected tool options, no task/preset metadata or hidden drafts',()=>{
  for(const tool of ['images','merge','split','optimize'])
    assert.deepEqual(queueInput(tool,{tool:'process',image:{Quality:''}}),{Op:'convert',ConvertOp:tool})
  for(const [tool,key,opts] of [['process','Image',image],['ocr','Ocr',{DPI:150,Deskew:false}],['ofd','Ofd',{Mode:'single',DPI:300,Deskew:false}],['office','Office',{Output:'pdf',Deskew:false}],['table','Table',{Format:'csv',Deskew:false}]]){
    const preset={tool,[key.toLowerCase()]:opts,name:'方案',Path:'not a tool option'}
    assert.deepEqual(queueInput(tool,preset),{Op:tool,[key]:opts})
    assert.equal(queueInput(tool,null),null)
    assert.equal(queueInput(tool,{tool:'qc',qc:qcDefaults}),null)
  }
  for(const tool of ['pages','raster','page-numbers','compare','text-review','qc'])
    assert.equal(queueInput(tool,{tool:'qc',qc:qcDefaults}),null)
})
