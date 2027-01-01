// Vite production UI + real TaskCenter exports through test-only stdio.
const assert=require('node:assert/strict'),fs=require('node:fs/promises'),path=require('node:path')
const {spawn}=require('node:child_process'),{createInterface}=require('node:readline')
const {chromium}=require(process.env.DOCTRANS_PLAYWRIGHT_MODULE||'playwright')
const root=path.resolve(process.argv[2]||path.join(__dirname,'../dist'))
async function main(){
 const proc=spawn(path.resolve(process.argv[3]),['-test.run=^TestDeliveryBrowserFixture$'],{env:{...process.env,DOCTRANS_SYNTHETIC_DELIVERY_BRIDGE:'1'},stdio:['pipe','pipe','inherit']})
 const lines=createInterface({input:proc.stdout}),pending=new Map();let seq=0,browser,page
 const done=new Promise((resolve,reject)=>{const die=e=>{for(const q of pending.values())q.reject(e);pending.clear();reject(e)};proc.once('error',die);proc.once('exit',n=>n===0?resolve():die(Error('fixture exit '+n)))})
 lines.on('line',line=>{if(line.startsWith('DELIVERY_REPLY ')){const m=JSON.parse(line.slice(15)),q=pending.get(m.seq);pending.delete(m.seq);m.error?q.reject(Error(m.error)):q.resolve(m.value)}})
 const call=(Op,args={})=>new Promise((resolve,reject)=>{const Seq=++seq;pending.set(Seq,{resolve,reject});proc.stdin.write(JSON.stringify({Seq,Op,...args})+'\n')})
 try{
  const ids=await call('ids');browser=await chromium.launch({headless:true,...(process.env.DOCTRANS_CHROMIUM?{executablePath:process.env.DOCTRANS_CHROMIUM}:{})})
  page=await browser.newPage({viewport:{width:1160,height:820}})
  const origin='http://doctrans.test',denied=[],errors=[]
  page.setDefaultTimeout(30000);page.on('pageerror',e=>errors.push(e.message))
  await page.route('**/*',async route=>{
   const u=new URL(route.request().url())
   if(route.request().method()!=='GET'||u.origin!==origin){denied.push(u.href);return route.abort()}
   const local=path.resolve(root,'.'+(u.pathname==='/'?'/index.html':decodeURIComponent(u.pathname)))
   if(!local.startsWith(root+path.sep))return route.abort()
   await route.fulfill({body:await fs.readFile(local),contentType:({'.html':'text/html; charset=utf-8','.css':'text/css','.js':'application/javascript','.svg':'image/svg+xml'})[path.extname(local)]||'application/octet-stream'})
  })
  await page.exposeFunction('deliveryCall',call)
  await page.addInitScript(()=>{
   const f=window.deliveryCall
   window.deliveryCalls={checks:[],exports:[],cancels:[],actions:0}
   window.go={main:{App:{
    Settings:async()=>({Mode:'quick',Dark:false}),Save:async()=>{},Tasks:async()=>[],BatchTasks:()=>f('Tasks'),WatchRules:async()=>[],WatchHistory:async()=>[],FulltextStats:async()=>({Docs:0,Pages:0,Chars:0}),
    ReviewBatchDelivery:async(ID,Token)=>{window.deliveryCalls.checks.push({ID,Token});const r=await f('ReviewBatchDelivery',{ID,Token});window.deliveryReview=r;return r},
    ExportBatchDelivery:async(ID,Version,IncludePaths,Token)=>{window.deliveryCalls.exports.push({ID,Version,IncludePaths,Token});const r=await f('ExportBatchDelivery',{ID,Version,IncludePaths,Token});window.deliveryReceipt=r;return r},
    CancelBatchDelivery:async Token=>{window.deliveryCalls.cancels.push(Token);return f('CancelBatchDelivery',{Token})},
    ControlBatchTask:async()=>{window.deliveryCalls.actions++;throw Error('not allowed in this fixture')},RetryBatchItem:async()=>{window.deliveryCalls.actions++;throw Error('not allowed')},CreateBatchTask:async()=>{window.deliveryCalls.actions++;throw Error('not allowed')}
   }}}
   window.runtime={EventsOn:()=>()=>{},OnFileDrop(){},OnFileDropOff(){}}
  })
  await page.goto(origin)
  await page.getByRole('button',{name:'任务中心',exact:true}).click()
  const card=(name)=>page.locator('.panel .card').filter({has:page.getByText(name,{exact:true})})
  const modal=page.getByRole('dialog',{name:'核对并导出交付清单'})
  const trigger=(name)=>card(name).getByRole('button',{name:'核对并导出交付清单'})
  const open=async name=>{await trigger(name).click();await modal.waitFor();await modal.getByLabel('产物记录核对结果').waitFor()}
  const close=async()=>{await modal.getByRole('button',{name:'关闭',exact:true}).click();await modal.waitFor({state:'detached'})}
  const exportBtn=()=>modal.getByRole('button',{name:'选择位置并导出 CSV'})
  const saved=modal.getByLabel('交付清单保存回执')
  await card('合并 PDF').getByRole('button',{name:'查看文件',exact:true}).click()
  assert.match(await card('合并 PDF').getByLabel('整批产物记录').innerText(),/1 件/)
  await open('合并 PDF')
  let r=await page.evaluate(()=>window.deliveryReview)
  assert.equal(r.Inputs,2);assert.equal(r.Products,1);assert.equal(r.Matching,1)
  assert.equal(await modal.getByRole('checkbox').isChecked(),false)
  assert.equal(await page.evaluate(()=>window.deliveryCalls.exports.length),0)
  assert.equal((await call('verify')).reports,0)
  for(const width of [780,390]){await page.setViewportSize({width,height:700});assert.ok(await modal.evaluate(d=>d.scrollWidth<=d.clientWidth+1),'overflow '+width)}
  await page.setViewportSize({width:1160,height:820})
  await exportBtn().click();await saved.waitFor()
  assert.match(await saved.innerText(),/已保存 3 行明细/)
  let rc=await page.evaluate(()=>window.deliveryReceipt);assert.equal(rc.Rows,3)
  let csv=await fs.readFile(rc.Path,'utf8');assert.ok(csv.startsWith('\uFEFF'));assert.match(csv,/merge\.pdf/);assert.ok(!csv.includes('/tmp/')&&!csv.includes('/workspace/'))
  assert.equal((await call('verify')).reports,1)
  await close();assert.equal(await trigger('合并 PDF').evaluate(b=>b===document.activeElement),true)
  console.log('PASS real TaskCenter merge: one shared product, three CSV rows, no path disclosure by default, explicit export only, dialog responsive and focus restored')
  await open('拆分 PDF');r=await page.evaluate(()=>window.deliveryReview);assert.equal(r.Products,2);assert.equal(r.Matching,2)
  await call('mutateSplit');await exportBtn().click()
  await modal.getByRole('alert').waitFor();assert.match(await modal.getByRole('alert').innerText(),/已改变/);assert.equal(await saved.count(),0)
  assert.equal((await call('verify')).reports,1)
  await modal.getByRole('button',{name:'重新核对'}).click();await modal.getByLabel('产物记录核对结果').waitFor()
  r=await page.evaluate(()=>window.deliveryReview);assert.equal(r.Missing,1);assert.equal(r.Changed,1);assert.equal(r.Matching,0)
  await modal.getByRole('checkbox').check();await exportBtn().click();await saved.waitFor()
  rc=await page.evaluate(()=>window.deliveryReceipt);assert.equal(rc.Rows,3)
  csv=await fs.readFile(rc.Path,'utf8')
  assert.match(csv,/已改变：SHA-256 不一致/);assert.match(csv,/缺失/);assert.match(csv,/\/tmp\/|\/workspace\//)
  await close()
  console.log('PASS split removal + same-size same-mtime replacement invalidates review; fresh explicit path export contains both missing/changed records and no guessed extras')
  await open('压缩 PDF');r=await page.evaluate(()=>window.deliveryReview);assert.equal(r.Skipped,1);assert.equal(r.Products,0);assert.equal(r.Succeeded,0)
  assert.match(await card('压缩 PDF').innerText(),/无收益，未生成副本/)
  await call('pickerCancel',{Mode:'yes'});await exportBtn().click();await modal.getByText('已取消保存，未生成清单。',{exact:true}).waitFor()
  assert.equal(await saved.count(),0);assert.equal((await call('verify')).reports,2)
  await call('pickerCancel',{Mode:'no'});await close()
  console.log('PASS real no-gain optimize is skipped/no product, canceled simulated directory picker cannot create a CSV')
  const v=await call('verify');assert.equal(v.reports,2);assert.ok(v.originals>=2)
  assert.deepEqual(errors,[]);assert.deepEqual(denied,[]);assert.equal(await page.evaluate(()=>window.deliveryCalls.actions),0)
  assert.deepEqual(await page.evaluate(()=>window.deliveryCalls.exports.map(x=>x.IncludePaths)),[false,false,true,false])
  console.log('PASS original SHA and merge product unchanged, exactly two atomic reports, zero external requests/page errors or task mutations')
 }finally{if(browser)await browser.close();proc.stdin.end();await done}
}
main().catch(e=>{console.error(e);process.exitCode=1})
