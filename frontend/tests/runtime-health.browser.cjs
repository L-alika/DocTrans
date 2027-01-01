// Real production Vue + test-only native adapter invoking Go component
// inspection/child-process self-check with synthetic filesystem fixtures.
const assert=require('node:assert/strict'), fs=require('node:fs/promises'), path=require('node:path'), os=require('node:os'), http=require('node:http'), {spawn}=require('node:child_process')
const {chromium}=require(process.env.DOCTRANS_PLAYWRIGHT_MODULE||'playwright')
const dist=path.resolve(process.argv[2]), driver=path.resolve(process.argv[3])
async function main(){
 const tmp=await fs.mkdtemp(path.join(os.tmpdir(),'doctrans-runtime-fixture-')), jobs=new Map(), calls=[], rejected=[]
 let activeOffice=0,maxOffice=0,activeOcr=0,maxOcr=0,holdNextOcr=false,releaseOcr
 const python=path.join(tmp,'ocr/python/python.exe'),office=path.join(tmp,'libreoffice/program/soffice.exe'), models=path.join(tmp,'ocr/models'), marker=path.join(tmp,'probe-started')
 const write=async(f,v)=>{await fs.mkdir(path.dirname(f),{recursive:true});await fs.writeFile(f,v,{mode:0o700})}
 const py=(code)=>write(python,'#!/bin/sh\n'+code+'\n')
 const of=(code)=>write(office,'#!/bin/sh\n'+code+'\n')
 const run=(mode,token='')=>new Promise((resolve,reject)=>{
  calls.push(mode)
  if(mode==='office'){activeOffice++;maxOffice=Math.max(maxOffice,activeOffice)}
  if(mode==='ocr'){activeOcr++;maxOcr=Math.max(maxOcr,activeOcr)}
  const proc=spawn(driver,[tmp,mode],{stdio:['pipe','pipe','pipe']})
  let out='',err='';if(token)jobs.set(token,proc)
  proc.stdout.on('data',x=>{out+=x});proc.stderr.on('data',x=>{err+=x})
  const finish=fn=>{if(mode==='office')activeOffice--;if(mode==='ocr')activeOcr--;fn()}
  proc.on('error',reject);proc.on('close',code=>{
   jobs.delete(token)
   if(code){finish(()=>reject(Error(err)));return}
   try{
    const value=JSON.parse(out)
    if(mode==='ocr'&&holdNextOcr){
      holdNextOcr=false
      releaseOcr=()=>{releaseOcr=undefined;finish(()=>resolve(value))}
    }else finish(()=>resolve(value))
   }catch(e){finish(()=>reject(e))}
  })
 })
 const srv=http.createServer(async(req,res)=>{
  try{const u=new URL(req.url,'http://localhost'),f=path.resolve(dist,'.'+(u.pathname==='/'?'/index.html':decodeURIComponent(u.pathname)))
   if(req.method!=='GET'||!f.startsWith(dist+path.sep))throw Error()
   res.setHeader('Content-Type',({'.html':'text/html; charset=utf-8','.js':'application/javascript','.css':'text/css','.mjs':'application/javascript'})[path.extname(f)]||'application/octet-stream');res.end(await fs.readFile(f))
  }catch{res.writeHead(404);res.end()}
 })
 let browser
 await new Promise(ok=>srv.listen(0,'127.0.0.1',ok))
 const origin='http://127.0.0.1:'+srv.address().port
 try{
  await py('printf "not initialized\\n"');await of('exit 7')
  await write(path.join(tmp,'ocr/rapidocr_service.py'),'synthetic service')
  for(const name of ['ch_PP-OCRv6_medium_det_infer.onnx','ch_PP-OCRv6_medium_rec_infer.onnx'])await write(path.join(models,name),'synthetic model'.repeat(100))
  browser=await chromium.launch({headless:true,...(process.env.DOCTRANS_CHROMIUM?{executablePath:process.env.DOCTRANS_CHROMIUM}:{})})
  const ctxt=await browser.newContext({viewport:{width:1160,height:700}})
  await ctxt.route('**/*',r=>{if(r.request().url().startsWith(origin+'/')&&r.request().method()==='GET')return r.continue();rejected.push(r.request().url());return r.abort()})
  await ctxt.exposeFunction('nativeRead',(mode,token)=>run(mode,token))
  await ctxt.exposeFunction('nativeCancel',token=>{const p=jobs.get(token);if(!p)return false;p.stdin.write('cancel\n');return true})
  await ctxt.addInitScript(()=>{
   const app={
    Settings:async()=>({Mode:'quick',Dark:false}),Save:async()=>{},
    Tasks:async()=>[{ID:1,Name:'合成批次',Status:'done',Count:1,Bytes:100,Errors:0,Skipped:0,Hits:0,ByKind:{Office:1}}],
    Page:async()=>[{Path:'R:\\synthetic.docx',Kind:'Office',Size:100,Detail:'合成'}],
    BatchTasks:async()=>[],WatchRules:async()=>[],WatchHistory:async()=>[],
    LicenseStatus:async()=>({State:'trial',Features:[],Message:'合成环境'}),
    UpdateConfig:async()=>({ManifestURL:''}),LegacyCandidates:async()=>[],
    GetConversionPresets:async()=>[],
    RuntimeDiagnostics:(full,token)=>window.nativeRead(full?'full':'static',token),
    CancelRuntimeDiagnostics:token=>window.nativeCancel(token),
    OcrStatus:()=>window.nativeRead('ocr',''),OfficeStatus:()=>window.nativeRead('office','')
   };window.go={main:{App:app}}
   window.runtime={EventsOn:()=>()=>{},OnFileDrop(){},OnFileDropOff(){}}
  })
  const page=await ctxt.newPage();page.setDefaultTimeout(10000);const errors=[];page.on('pageerror',e=>errors.push(String(e)))
  const btn=name=>page.getByRole('button',{name,exact:true}), health=page.locator('.runtime-health'), cards=health.locator('article')
  const log=s=>console.log('PASS',s)
  const waitState=async(i,label)=>cards.nth(i).getByText(label,{exact:true}).waitFor()
  await page.goto(origin);await btn('授权与更新').click();await waitState(0,'组件缺失或损坏');await waitState(1,'文件检查通过');await waitState(2,'尚未验证')
  assert.equal(calls.filter(x=>x==='full').length,0);await cards.nth(0).locator('summary').click()
  assert.match(await cards.nth(0).innerText(),/rapidocr_wrapper.py/);assert.match(await cards.nth(0).innerText(),/ppocr_keys_v6.txt/)
  log('mount static only; exact missing wrapper, dictionary, classifier; no private WebView claim')
  await btn('运行组件自检').click();await waitState(1,'自检未通过');assert.match(await cards.nth(1).innerText(),/exit status 7/)
  log('real failing Office child reported failure; absent OCR not executed')
  await write(path.join(tmp,'ocr/rapidocr_wrapper.py'),'synthetic wrapper');await write(path.join(models,'ppocr_keys_v6.txt'),'中文');await write(path.join(models,'ch_ppocr_mobile_v2.0_cls_infer.onnx'),'synthetic model'.repeat(100))
  await py(`printf '{"ok":true,"status":"initialized","engine_initialized":true,"model_version":"v6"}\\n'`)
  await of(`printf 'LibreOffice 26.2.1.2\\n'`)
  await btn('刷新文件检查').click();await waitState(0,'文件检查通过');assert.match(await cards.nth(0).innerText(),/未验证引擎初始化/)
  await btn('运行组件自检').click();await waitState(0,'本机自检通过');await waitState(1,'本机自检通过');assert.match(await cards.nth(1).innerText(),/未执行文档转换/)
  log('repair -> refresh static -> explicit synthetic child initialization/version verified')
  for(const width of [320,390,780,1160]){
   await page.setViewportSize({width,height:700})
   for(const name of ['刷新文件检查','运行组件自检']){
    await btn(name).scrollIntoViewIfNeeded()
    const r=await btn(name).boundingBox();assert.ok(r&&r.x>=0&&r.x+r.width<=width+1,JSON.stringify({width,r}))
   }
   assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1))
  }
  log('320/390/780/1160 no page horizontal overflow; both action buttons reachable')
  // Cancel a real bounded Go diagnostic context while its synthetic child sleeps.
  await py(`printf started > '${marker}'; exec /bin/sleep 10`)
  await btn('运行组件自检').click();await btn('取消自检').waitFor()
  for(let i=0;i<100;i++){try{await fs.access(marker);break}catch{await new Promise(ok=>setTimeout(ok,25))}}
  await fs.access(marker);await btn('取消自检').click();await health.getByText('本次自检已取消，未确认组件就绪。',{exact:true}).waitFor();assert.equal(await cards.count(),0)
  log('actual Go context cancellation stops child; no stale result or success')
  // Returning from another tab must not reuse a previous ready state.
  await btn('文档转换').click()
  const selector=page.locator('select').filter({has:page.locator('option[value="office"]')}).first()
  await selector.selectOption('office');if(await page.locator('.options:not([open])').count())await page.locator('.options summary').click();await page.getByText(/LibreOffice 26.2.1.2 版本响应已核实/).first().waitFor()
  await of('exit 7')
  await btn('授权与更新').click();await waitState(1,'文件检查通过')
  await btn('文档转换').click();if(await page.locator('.options:not([open])').count())await page.locator('.options summary').click();await page.getByText(/LibreOffice 版本检查未通过/).first().waitFor()
  assert.ok(await btn('重新检查 Office').isVisible())
  await of(`printf 'LibreOffice 26.2.1.2\\n'`)
  await btn('重新检查 Office').click();await page.getByText(/LibreOffice 26.2.1.2 版本响应已核实/).first().waitFor()
  log('return to conversion recomputes stale Office status; user recovery refresh succeeds')

  // A version process already in flight can describe the previous component.
  // Returning to the tool while that call is still resolving must queue a fresh
  // check rather than expose the old positive response.
  const oldStarted=path.join(tmp,'old-office-started')
  const oldCalls=calls.filter(x=>x==='office').length
  await of(`printf 'LibreOffice 26.2.1.2\\n'; printf started > '${oldStarted}'; exec /bin/sleep 2`)
  await btn('重新检查 Office').click()
  for(let i=0;i<100;i++){try{await fs.access(oldStarted);break}catch{await new Promise(ok=>setTimeout(ok,25))}}
  await fs.access(oldStarted)
  await btn('授权与更新').click();await waitState(1,'文件检查通过')
  // Replace the synthetic component while the first process is still alive.
  await write(office+'.replacement','#!/bin/sh\nexit 7\n')
  await fs.rename(office+'.replacement',office)
  await btn('文档转换').click()
  if(await page.locator('.options:not([open])').count())await page.locator('.options summary').click()
  try{await page.getByText(/LibreOffice 版本检查未通过/).first().waitFor({timeout:6500})}
  catch(e){console.log('OBSERVED stale query',JSON.stringify({newOfficeCalls:calls.filter(x=>x==='office').length-oldCalls,oldReadyVisible:await page.getByText(/LibreOffice 26.2.1.2 版本响应已核实/).first().isVisible(),maxOffice}));throw e}
  assert.equal(calls.filter(x=>x==='office').length,oldCalls+2,'must check the current component once after pre-existing probe')
  assert.equal(maxOffice,1,'same component should not execute simultaneous version queries')
  log('in-flight old Office query plus navigation and component replacement cannot yield a stale Ready; fresh serialized check required')

  // The OCR file check is fast but the native bridge may return slowly.
  // Hold a genuinely read old Go response rather than inventing Ready.
  await selector.selectOption('ocr')
  if(await page.locator('.options:not([open])').count())await page.locator('.options summary').click()
  await page.getByText(/PP-OCR v6 所需文件检查通过/).first().waitFor()
  const oldOcrCalls=calls.filter(x=>x==='ocr').length
  holdNextOcr=true;await btn('重新检查 OCR').click()
  for(let i=0;i<100&&!releaseOcr;i++)await new Promise(ok=>setTimeout(ok,25))
  assert.equal(typeof releaseOcr,'function')
  await btn('授权与更新').click();await waitState(0,'文件检查通过')
  await fs.rm(path.join(tmp,'ocr/rapidocr_wrapper.py'))
  await btn('文档转换').click()
  if(await page.locator('.options:not([open])').count())await page.locator('.options summary').click()
  releaseOcr()
  await page.getByText(/rapidocr_wrapper.py：文件不存在或不可访问/).first().waitFor()
  assert.equal(calls.filter(x=>x==='ocr').length,oldOcrCalls+2)
  assert.equal(maxOcr,1)
  log('in-flight actual old OCR file check held at native boundary; reentry waits for new serialized check and missing wrapper, not stale eligibility')
  assert.deepEqual(rejected,[]);assert.deepEqual(errors,[]);console.log('PASS no external requests and no browser exceptions',calls)
 }finally{
  if(releaseOcr)releaseOcr()
  for(const p of jobs.values())p.stdin.write('cancel\n')
  if(browser)await browser.close()
  await new Promise(ok=>srv.close(ok));await fs.rm(tmp,{recursive:true,force:true})
 }
}
main().catch(e=>{console.error(e);process.exitCode=1})
