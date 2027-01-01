// Production Vue + actual Go Scanner/Queue/scan-compression test-only stdio.
const assert=require('node:assert/strict'),fs=require('node:fs/promises'),path=require('node:path')
const {spawn}=require('node:child_process'),{createInterface}=require('node:readline')
const {chromium}=require(process.env.DOCTRANS_PLAYWRIGHT_MODULE||'playwright')
const root=path.resolve(process.argv[2]||path.join(__dirname,'../dist'))
async function main(){
 const proc=spawn(path.resolve(process.argv[3]),['-test.run=^TestScanCompressionBrowserFixture$'],{env:{...process.env,DOCTRANS_SYNTHETIC_SCAN_BRIDGE:'1'},stdio:['pipe','pipe','inherit']})
 const lines=createInterface({input:proc.stdout}),pending=new Map();let seq=0,browser,page
 const done=new Promise((resolve,reject)=>{const die=e=>{for(const q of pending.values())q.reject(e);pending.clear();reject(e)};proc.once('error',die);proc.once('exit',n=>n===0?resolve():die(Error('fixture exit '+n)))})
 lines.on('line',line=>{
  if(line.startsWith('SCAN_REPLY ')){const m=JSON.parse(line.slice(11)),q=pending.get(m.seq);pending.delete(m.seq);m.error?q.reject(Error(m.error)):q.resolve(m.value)}
  else if(line.startsWith('SCAN_STEP ')&&page){const e=JSON.parse(line.slice(10));void page.evaluate(v=>window.fixtureEvents?.['scan-compress-step']?.(v),e).catch(()=>{})}
 })
 const call=(Op,args={})=>new Promise((resolve,reject)=>{const Seq=++seq;pending.set(Seq,{resolve,reject});proc.stdin.write(JSON.stringify({Seq,Op,...args})+'\n')})
 try{
  browser=await chromium.launch({headless:true,...(process.env.DOCTRANS_CHROMIUM?{executablePath:process.env.DOCTRANS_CHROMIUM}:{})})
  page=await browser.newPage({viewport:{width:1160,height:820}})
  const origin='http://doctrans.test',outbound=[],errors=[]
  page.setDefaultTimeout(30000);page.on('pageerror',e=>errors.push(e.message))
  await page.route('**/*',async route=>{
   const u=new URL(route.request().url())
   if(route.request().method()!=='GET'||u.origin!==origin){outbound.push(u.href);return route.abort()}
   const local=path.resolve(root,'.'+(u.pathname==='/'?'/index.html':decodeURIComponent(u.pathname)))
   if(!local.startsWith(root+path.sep))return route.abort()
   await route.fulfill({body:await fs.readFile(local),contentType:({'.html':'text/html; charset=utf-8','.css':'text/css','.js':'application/javascript','.svg':'image/svg+xml'})[path.extname(local)]||'application/octet-stream'})
  })
  await page.exposeFunction('scanFixtureCall',call)
  await page.addInitScript(()=>{
   const f=window.scanFixtureCall
   window.fixtureEvents={};window.scanCalls={inspect:[],compress:[],cancel:[],batch:[]}
   window.go={main:{App:{
    Settings:async()=>({Mode:'quick',Dark:false}),Save:async()=>{},Tasks:()=>f('Tasks'),Pick:()=>f('Pick'),Page:(ID,Offset)=>f('Page',{ID,Offset}),
    InspectScanCompression:async(ID,Token)=>{window.scanCalls.inspect.push({ID,Token});const r=await f('InspectScanCompression',{ID,Token});window.scanInfo=r;return r},
    CompressScanPDF:async(ID,Version,Quality,Token)=>{window.scanCalls.compress.push({ID,Version,Quality,Token});const r=await f('CompressScanPDF',{ID,Version,Quality,Token});window.scanResult=r;return r},
    CancelScanCompression:async Token=>{window.scanCalls.cancel.push(Token);return f('CancelScanCompression',{Token})},
    CreateBatchTask:async spec=>{window.scanCalls.batch.push(spec);return {Cancelled:true}},
    BatchTasks:async()=>[],WatchRules:async()=>[],WatchHistory:async()=>[]
   }}}
   window.runtime={EventsOn:(name,cb)=>{window.fixtureEvents[name]=cb;return()=>delete window.fixtureEvents[name]},OnFileDrop(){},OnFileDropOff(){}}
  })
  const btn=n=>page.getByRole('button',{name:n,exact:true}),tool=page.getByLabel('处理方式'),modal=page.getByRole('dialog',{name:'扫描图像压缩（有损）'})
  const choose=async(mode,count=1)=>{
   await call('pickMode',{Mode:mode});const old=(await call('Tasks')).length;await btn('选择文件').click()
   await page.waitForFunction(async ({old,count})=>{
    const tasks=await window.go.main.App.Tasks(),last=tasks.at(-1),select=document.querySelector('select[aria-label="当前批次"]')
    return tasks.length>old&&last.Status==='done'&&(!select||select.value===String(last.ID))&&document.querySelector('.source-caption p')?.innerText.includes('已扫描 · '+count+' 个文件')
   },{old,count});await tool.selectOption('optimize')
  }
  const open=async()=>{await btn('扫描图像压缩（有损）').click();await modal.waitFor()}
  const close=async()=>{await modal.getByRole('button',{name:'关闭',exact:true}).click();await modal.waitFor({state:'detached'})}
  const confirm=()=>modal.getByRole('checkbox').check()
  const commit=()=>modal.getByRole('button',{name:'选择保存位置并压缩'}).click()
  const receipt=modal.getByLabel('扫描压缩结果')
  await page.goto(origin);await choose('two',2)
  assert.equal(await btn('扫描图像压缩（有损）').isDisabled(),true)
  await choose('normal');await tool.selectOption('merge')
  await btn('查找工具').click();await page.getByRole('dialog',{name:'查找工具'}).waitFor()
  await page.getByLabel('按名称或用途').fill('压缩扫描件');await page.locator('dialog[open] button[data-tool="optimize"]').click()
  assert.equal(await tool.inputValue(),'optimize')
  assert.deepEqual(await page.evaluate(()=>[window.scanCalls.inspect.length,window.scanCalls.batch.length]),[0,0])
  await open()
  await modal.getByLabel('扫描预检摘要').waitFor()
  assert.equal(await modal.getByRole('button',{name:'选择保存位置并压缩'}).isDisabled(),true)
  assert.equal(await page.locator('.find-tool').isDisabled(),true)
  await modal.getByRole('button',{name:'关闭',exact:true}).focus()
  const old=await call('Tasks'),prior=await page.evaluate(()=>[window.scanCalls.inspect.length,window.scanCalls.compress.length])
  await page.keyboard.press('Control+k');await page.keyboard.press('Control+o')
  assert.equal(await page.locator('dialog[open]').count(),1);assert.equal((await call('Tasks')).length,old.length)
  await call('pickMode',{Mode:'two'});const bg=await call('Pick')
  await page.waitForFunction(async bg=>(await window.go.main.App.Tasks()).some(t=>t.ID===bg&&t.Status==='done'),bg)
  await page.evaluate(bg=>window.fixtureEvents['scan-added'](bg),bg)
  await page.waitForFunction(n=>document.querySelector('select[aria-label="当前批次"]')?.options.length===n,old.length+1)
  assert.equal(await page.locator('select[aria-label="当前批次"]').inputValue(),String(old.at(-1).ID))
  assert.deepEqual(await page.evaluate(()=>[window.scanCalls.inspect.length,window.scanCalls.compress.length]),prior)
  console.log('PASS Finder alias selects structure option without running; real compression modal isolates Ctrl+K/Ctrl+O, pending background batch and exact input')
  assert.equal(await modal.locator('input[value=clear]').isChecked(),true)
  assert.equal(await page.evaluate(()=>window.scanCalls.compress.length),0)
  assert.equal((await call('verify')).copies,0)
  for(const width of [780,390]){await page.setViewportSize({width,height:700});assert.ok(await modal.evaluate(d=>d.scrollWidth<=d.clientWidth+1),'overflow '+width)}
  await page.setViewportSize({width:1160,height:820})
  await modal.locator('input[value=compact]').check();await confirm();await commit();await receipt.waitFor()
  assert.match(await receipt.innerText(),/已生成有损压缩副本/);assert.match(await receipt.innerText(),/实际节省/);assert.match(await receipt.innerText(),/scan-compressed.pdf/)
  let r=await page.evaluate(()=>window.scanResult)
  assert.ok(r.Saved&&r.OutputBytes<r.SourceBytes&&r.Pages===1)
  let writes=await page.evaluate(()=>window.scanCalls.compress)
  assert.equal(writes.length,1);assert.equal(writes[0].Quality,'compact');assert.match(writes[0].Version,/^[a-f0-9]{64}$/)
  assert.equal((await call('verify')).copies,1)
  await close();assert.equal(await btn('扫描图像压缩（有损）').evaluate(e=>document.activeElement===e),true);assert.equal(await btn('扫描图像压缩（有损）').evaluate(b=>b===document.activeElement),true)
  console.log('PASS actual selection + explicit risk confirmation, compact profile, real output and bytes, native modal no horizontal overflow at 780/390, focus return')
  await choose('tiny');await open();await modal.getByLabel('扫描预检摘要').waitFor();await confirm();await commit();await receipt.waitFor()
  assert.match(await receipt.innerText(),/未生成副本/);assert.doesNotMatch(await receipt.innerText(),/已生成有损压缩副本/)
  assert.equal((await call('verify')).copies,1);await close()
  console.log('PASS already-efficient JPEG: no fake output and no additional product')
  await choose('ocr');await open();await modal.getByRole('alert').waitFor()
  assert.match(await modal.getByRole('alert').innerText(),/OCR|文字/)
  assert.equal(await modal.getByRole('button',{name:'选择保存位置并压缩'}).count(),0);await close()
  console.log('PASS hidden OCR refused by real Go preflight')
  await choose('normal');await open();await modal.getByLabel('扫描预检摘要').waitFor()
  await call('pickerCancel',{Mode:'yes'});await confirm();await commit()
  await modal.getByText('已取消保存，未产生副本。',{exact:true}).waitFor()
  assert.equal(await receipt.count(),0);assert.equal((await call('verify')).copies,1)
  await call('pickerCancel',{Mode:'no'});await close()
  console.log('PASS canceled simulated native chooser: no compression output')
  await choose('stale');await open();await modal.getByLabel('扫描预检摘要').waitFor()
  await call('mutate');await confirm();await commit();await modal.getByRole('alert').waitFor()
  assert.match(await modal.getByRole('alert').innerText(),/已改变/)
  assert.equal(await modal.getByRole('button',{name:'选择保存位置并压缩'}).count(),0);await close()
  console.log('PASS same-size/same-mtime source edit invalidates preflight and requires recheck')
  const verified=await call('verify');assert.deepEqual(verified,{copies:1,originals:4})
  assert.deepEqual(outbound,[]);assert.deepEqual(errors,[]);assert.equal(await page.evaluate(()=>window.scanCalls.batch.length),0)
  console.log('PASS original SHA and source directory verified; one exclusive output only; zero outbound requests or default queue submission')
 }finally{if(browser)await browser.close();proc.stdin.end();await done}
}
main().catch(e=>{console.error(e);process.exitCode=1})
