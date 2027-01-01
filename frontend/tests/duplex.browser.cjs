// Built Vue desktop + actual Go Queue/duplex sessions over a test-only loopback
// bridge. Simulates native picker/directory selection; never use real documents.
// Require DOCTRANS_DUPLEX_BRIDGE, DOCTRANS_DUPLEX_FIXTURES,
// DOCTRANS_PLAYWRIGHT_MODULE and optionally DOCTRANS_CHROMIUM.
const fs=require('node:fs/promises'),path=require('node:path'),assert=require('node:assert/strict')
const {spawn,execFileSync}=require('node:child_process'),{createHash}=require('node:crypto')
const {chromium}=require(process.env.DOCTRANS_PLAYWRIGHT_MODULE||'playwright')
const root=process.env.DOCTRANS_DUPLEX_FIXTURES,dist=path.resolve(process.env.DOCTRANS_TEST_DIST||path.join(__dirname,'../dist'))
const exe=process.env.DOCTRANS_DUPLEX_BRIDGE
const baseline=process.argv.includes('--baseline')
const sha=b=>createHash('sha256').update(b).digest('hex')
async function main(){
 assert.ok(root&&exe)
 assert.equal(await fs.readFile(path.join(root,'synthetic-only'),'utf8'),'duplex-fixtures')
 const originalNames=(await fs.readdir(root)).filter(x=>x.endsWith('.pdf'))
 const original=Object.fromEntries(await Promise.all(originalNames.map(async n=>[n,sha(await fs.readFile(path.join(root,n)))])))
 const proc=spawn(exe,[root,dist],{stdio:['ignore','pipe','pipe']})
 let browser,exit
 const origin=await new Promise((ok,fail)=>{
  proc.once('error',fail);proc.once('exit',c=>fail(Error('bridge exit '+c)))
  proc.stdout.once('data',b=>ok(b.toString().trim()))
 })
 proc.stderr.on('data',b=>console.error(b.toString()))
 const records=[],errors=[],external=[]
 try{
  browser=await chromium.launch({headless:true,...(process.env.DOCTRANS_CHROMIUM?{executablePath:process.env.DOCTRANS_CHROMIUM}:{})})
  const context=await browser.newContext({viewport:{width:900,height:660}})
  await context.route('**/*',r=>{
   const u=new URL(r.request().url())
   if(u.origin===origin&&(r.request().method()==='GET'||(r.request().method()==='POST'&&u.pathname==='/bridge/command')))return r.continue()
   external.push(r.request().url());return r.abort()
  })
  await context.addInitScript(()=>{
   let selected=0
   const S=window.fixture={next:1, calls:[],cancel:false,events:{},picks:0,background:false}
   const read=async url=>{const r=await fetch(url);const body=await r.json();if(body.error)throw Error(body.error);return body.value}
   const command=async(op,request)=>{
    if(op==='export'){
      S.calls.push({id:request.ID,req:request.Request})
      if(S.cancel){S.cancel=false;return {Dir:'',Pages:0}}
    }
    const r=await fetch('./bridge/command?op='+op,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(request)})
    const body=await r.json();if(body.error)throw Error(body.error);if(op==='export')S.lastResult=body.value
    if(op==='inspect')S.lastToken=body.value.Token
    return body.value
   }
   window.go={main:{App:{
    Settings:async()=>({Mode:'quick',Dark:false}),Save:async()=>{},
    Pick:async()=>{S.picks++;S.background=false;return selected=S.next},Tasks:async()=>selected?(await read('./bridge/tasks')).filter(x=>x.ID===selected||(S.background&&x.ID===2)):[],
    Page:id=>read('./bridge/page?id='+id),ConversionPresets:async()=>({items:[],state:'ready',revision:''}),
    InspectDuplex:ID=>command('inspect',{ID}),CloseDuplex:Token=>command('close',{Token}),
    ExportDuplex:(ID,Token,Request)=>command('export',{ID,Token,Request}),
   }}}
   window.runtime={EventsOn:(name,cb)=>{S.events[name]=cb;return()=>delete S.events[name]},OnFileDrop(){},OnFileDropOff(){}}
  })
  const p=await context.newPage();p.setDefaultTimeout(12000);p.on('pageerror',e=>errors.push(String(e)))
  const btn=n=>p.getByRole('button',{name:n,exact:true}),dialog=p.getByRole('dialog',{name:'正反面扫描合并'})
  const pick=async id=>{await p.evaluate(x=>window.fixture.next=x,id);await btn('选择文件').click();await p.getByText('已扫描 · 2 个文件',{exact:false}).waitFor()}
  const open=async id=>{await pick(id);await p.getByLabel('合并方式').selectOption('duplex');await btn('核对正反面页序').click();await dialog.waitFor();await dialog.getByText('正在核实两份原件、页数和页面资源…').waitFor({state:'hidden'})}
  const save=btn('另存合并 PDF')
  const choose=async (front,order)=>{
   await dialog.getByRole('radio').nth(front-1).check()
   await dialog.getByLabel('反面扫描顺序').selectOption(order)
  }
  const confirm=()=>dialog.getByLabel('已核对正反面文件及页序')
  const waitRendered=async()=>{await dialog.getByText('正在渲染本组缩略图…').waitFor({state:'hidden'});assert.ok(await confirm().isEnabled())}
  const saveAndRead=async (n,expected,front,back)=>{
   await save.click();await dialog.getByText(new RegExp('已保存 '+n+' 页')).waitFor()
   const result=await p.evaluate(()=>window.fixture.lastResult)
   const output=path.join(result.Dir,'duplex.pdf')
   const text=execFileSync('pdftotext',['-layout',output,'-'],{encoding:'utf8'}).split('\f').map(x=>x.match(/[FB]-\d\d/g)?.[0]).filter(Boolean)
   assert.deepEqual(text,expected)
   records.push({output,expected,front,back,sourceOrder:(await p.evaluate(()=>window.fixture.calls.at(-1).req))})
  }
  await p.goto(origin);await btn('选择文件').waitFor()
  if(baseline){
   await pick(1)
   assert.ok(await btn('合并 PDF').isVisible());assert.equal(await p.getByLabel('合并方式').count(),0)
   console.log('PASS baseline: two selected scan PDFs can only be concatenated; no duplex input assignment or interleaved preview')
  }else{
   await pick(1)
   await btn('查找工具').click();await p.getByRole('dialog',{name:'查找工具'}).waitFor()
   await p.getByLabel('按名称或用途').fill('双面扫描');await p.locator('dialog[open] button[data-tool="merge"]').click()
   assert.equal(await p.getByLabel('处理方式').inputValue(),'merge')
   assert.equal(await p.getByLabel('合并方式').inputValue(),'standard')
   assert.deepEqual(await fs.readdir(path.join(root,'exports')),[])
   await p.getByLabel('合并方式').selectOption('duplex');await btn('核对正反面页序').click()
   await dialog.waitFor();await dialog.getByText('正在核实两份原件、页数和页面资源…').waitFor({state:'hidden'})
   assert.equal(await p.locator('.find-tool').isDisabled(),true)
   await btn('关闭').focus();await p.keyboard.press('Control+k');await p.keyboard.press('Control+o')
   assert.equal(await p.evaluate(()=>window.fixture.picks),1);assert.equal(await p.locator('dialog[open]').count(),1)
   await p.evaluate(()=>{window.fixture.background=true;window.fixture.events['scan-added'](2)})
   await p.waitForFunction(()=>document.querySelector('select[aria-label="当前批次"]')?.options.length===2)
   assert.equal(await p.locator('select[aria-label="当前批次"]').inputValue(),'1')
   assert.deepEqual(await p.evaluate(()=>window.fixture.calls),[])
   console.log('PASS Finder duplex alias selects merge only; modal blocks Ctrl+K/Ctrl+O and background batch switching')
   assert.equal(await save.isDisabled(),true)
   await choose(2,'reverse');await dialog.getByText(/页数不匹配/).waitFor();assert.equal(await save.isDisabled(),true)
   await choose(1,'reverse');await waitRendered()
   assert.equal(await dialog.locator('article').count(),8)
   assert.match(await dialog.locator('article').nth(1).innerText(),/反面 · 文件 2 原 4 页/)
   await confirm().check();assert.equal(await save.isDisabled(),true)
   await dialog.getByLabel(/确认最后一张纸只有正面/).check();await confirm().check()
   await btn('下一组').click();await waitRendered()
   assert.match(await dialog.locator('article').first().innerText(),/第 9 页.*正面 · 文件 1 原 5 页/s)
   assert.equal(await save.isEnabled(),true)
   for(const width of [390,780,1366]){
    await p.setViewportSize({width,height:660});assert.ok(await dialog.evaluate(el=>el.scrollWidth<=el.clientWidth+2))
   }
   console.log('PASS odd tail, explicit back reversal, swapped assignment rejection; two visual thumbnail groups, 390/780/1366px')
   await p.evaluate(()=>window.fixture.cancel=true);await save.click();await dialog.getByText('已取消保存').waitFor()
   assert.deepEqual(await fs.readdir(path.join(root,'exports')),[])
   await saveAndRead(9,['F-01','B-01','F-02','B-02','F-03','B-03','F-04','B-04','F-05'],'front.pdf','back-reverse.pdf')
   console.log('PASS Go reversed-back 9-page output, independent Poppler text, canceled native picker produced no file')
   const lastToken=await p.evaluate(()=>window.fixture.lastToken);await btn('关闭').click()
   await p.waitForFunction(async token=>!(await fetch('./duplex-preview/1/1',{headers:{'X-Duplex-Token':token}})).ok,lastToken)
   await dialog.waitFor({state:'detached'});assert.equal(await btn('核对正反面页序').evaluate(e=>document.activeElement===e),true)
   await open(2);await choose(1,'same');await waitRendered();await confirm().check()
   await saveAndRead(8,['F-01','B-01','F-02','B-02','F-03','B-03','F-04','B-04'],'front-equal.pdf','back-same.pdf')
   console.log('PASS Go same-order 8-page output, separate result directories; prior session invalidated on close')
   // Same bytes, new file identity: UI previously previewed the old object.
   const originalFront=path.join(root,'front-equal.pdf'),substitute=path.join(root,'synthetic-replacement.pdf')
   await fs.copyFile(originalFront,substitute);await fs.unlink(originalFront);await fs.rename(substitute,originalFront)
   await save.click();await dialog.getByRole('alert').filter({hasText:/原件身份|原件大小|重新预检/}).waitFor()
   assert.equal((await fs.readdir(path.join(root,'exports'))).length,2)
   console.log('PASS actual preview-to-save source replacement rejected, no additional file')

   await btn('关闭').click();await open(3);await choose(1,'same')
   await dialog.getByText(/页数不匹配/).waitFor();assert.equal(await save.isDisabled(),true)
   console.log('PASS incompatible page lengths cannot be submitted')
   await btn('关闭').click();await open(4)
   await dialog.getByRole('alert').filter({hasText:/签名/}).waitFor();assert.equal(await save.isDisabled(),true)
   await btn('关闭').click();await open(5)
   await dialog.getByRole('alert').filter({hasText:/加密/}).waitFor();assert.equal(await save.isDisabled(),true)
   assert.equal((await fs.readdir(path.join(root,'exports'))).length,2)
   console.log('PASS real signed and password-protected PDFs refused before output')
  }
  assert.deepEqual(errors,[]);assert.deepEqual(external,[])
  for(const [name,digest] of Object.entries(original))assert.equal(sha(await fs.readFile(path.join(root,name))),digest)
  await fs.writeFile(path.join(root,'duplex-receipts.json'),JSON.stringify({baseline,original,records,errors,external},null,2))
  console.log('PASS all input SHA-256 unchanged; zero external traffic/unhandled page errors')
 }finally{if(browser)await browser.close();proc.kill('SIGTERM');await new Promise(ok=>proc.once('close',ok))}
}
main().catch(e=>{console.error(e);process.exitCode=1})
