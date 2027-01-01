// QA only: route all requests to exact previously-built Vite assets; real Go
// TaskCenter via the opt-in synthetic core fixture. No external services.
const assert=require('node:assert/strict'),fs=require('node:fs/promises'),path=require('node:path')
const {spawn}=require('node:child_process'),{createInterface}=require('node:readline')
const {chromium}=require(process.env.DOCTRANS_PLAYWRIGHT_MODULE||'playwright')
const dist=path.resolve(process.argv[2]||path.join(__dirname,'../dist')),origin='http://doctrans-task-capabilities.test'
async function main(){
 const child=spawn(path.resolve(process.argv[3]),['-test.run=^TestTaskCapabilitiesBrowserFixture$','-test.v'],{env:{...process.env,DOCTRANS_SYNTHETIC_TASK_CAPABILITIES_BRIDGE:'1'},stdio:['pipe','pipe','inherit']})
 const lines=createInterface({input:child.stdout}),pending=new Map();let seq=0,browser,page
 const done=new Promise((res,rej)=>{child.once('error',rej);child.once('exit',n=>{if(n===0)res();else{const e=Error('Go fixture exit '+n);for(const q of pending.values())q.reject(e);pending.clear();rej(e)}})})
 lines.on('line',l=>{if(!l.startsWith('UX_REPLY ')){console.log('GO',l);return}const m=JSON.parse(l.slice(9)),q=pending.get(m.seq);if(!q)throw Error('unexpected reply');pending.delete(m.seq);m.error?q.reject(Error(m.error)):q.resolve(m.value)})
 const call=(Op,args={})=>new Promise((resolve,reject)=>{const Seq=++seq;pending.set(Seq,{resolve,reject});child.stdin.write(JSON.stringify({Seq,Op,...args})+'\n')})
 try{
 const ids=await call('ids');browser=await chromium.launch({headless:true,executablePath:process.env.DOCTRANS_CHROMIUM})
 page=await browser.newPage({viewport:{width:900,height:720}})
 page.setDefaultTimeout(12000)
 const errors=[],external=[]
 page.on('pageerror',e=>errors.push(e.message))
 await page.route('**/*',async route=>{
  const u=new URL(route.request().url())
  if(route.request().method()!=='GET'||u.origin!==origin){external.push(u.href);return route.abort()}
  const local=path.resolve(dist,'.'+(u.pathname==='/'?'/index.html':decodeURIComponent(u.pathname)))
  if(!local.startsWith(dist+path.sep))return route.abort()
  await route.fulfill({body:await fs.readFile(local),contentType:({'.html':'text/html; charset=utf-8','.js':'application/javascript','.css':'text/css','.svg':'image/svg+xml'})[path.extname(local)]||'application/octet-stream'})
 })
 await page.exposeFunction('uxCall',call)
 await page.addInitScript(()=>{
  window.calls=[];window.holdControl=false
  const invoke=async(op,args)=>{
   window.calls.push([op,args])
   if(op==='Control'&&window.holdControl){await new Promise(ok=>window.releaseControl=ok);window.holdControl=false}
   return window.uxCall(op,args)
  }
  window.go={main:{App:{
   Settings:async()=>({Mode:'quick',Dark:false}),Save:async()=>{},
   Tasks:async()=>{const rows=await window.uxCall('ScanRows');return [{ID:1,Name:'合成真实源图',Status:'done',Count:rows.length,Bytes:rows.reduce((n,f)=>n+f.Size,0),Errors:0,Skipped:0,ByKind:{'图片':rows.length}}]},
   Page:()=>window.uxCall('ScanRows'),TaskQueueAccepting:async()=>{if(window.queueGateFail)throw Error('合成桥状态传输失败');return window.uxCall('QueueAccepting')},
   BatchTasks:()=>window.uxCall('Tasks'),CreateBatchTask:async(_,Spec)=>{const v=await invoke('Create',{Spec});window.created=v;return v},
   WatchRules:async()=>[],WatchHistory:async()=>[],FulltextStats:async()=>({Docs:0,Pages:0,Chars:0}),
   ControlBatchTask:(ID,Action)=>invoke('Control',{ID,Action}),RetryBatchItem:(ID,Index)=>invoke('Retry',{ID,Index}),ReviewBatchDelivery:(ID,Token)=>invoke('Review',{ID,Token}),CancelBatchDelivery:async()=>true
  }}}
  window.runtime={EventsOn:()=>()=>{},OnFileDrop(){},OnFileDropOff(){}}
 })
 await page.goto(origin);await page.locator('button:enabled').filter({hasText:/^合成 PDF$/}).waitFor();await page.getByRole('button',{name:'任务中心',exact:true}).click()
 const live=page.locator('.panel .card').filter({has:page.getByText('中途暂停夹具',{exact:true})})
 const merge=page.locator('.panel .card').filter({has:page.getByText('合并 PDF',{exact:true})})
 const b=(card,name)=>card.getByRole('button',{name,exact:true})
 const dialog=page.getByRole('dialog',{name:'核对并导出交付清单'})
 const details=async(id)=>await call('state',{ID:id})
 const poll=async(id,pred)=>{for(let i=0;i<200;i++){const x=await details(id);if(pred(x))return x;await new Promise(r=>setTimeout(r,25))}throw Error('state poll timeout')}
 let x=await details(ids.live)
 assert.equal(x.task.Status,'paused');assert.equal(x.workerOwned,true);assert.equal(x.task.WorkerActive,true)
 assert.deepEqual([x.task.Done,x.task.Failed,x.task.Pending,x.task.Running],[1,1,1,0])
 await live.getByText('已暂停',{exact:true}).waitFor()
 for(const n of ['继续','取消','查看文件'])assert.equal(await b(live,n).isEnabled(),true,n)
 for(const n of ['继续并重试失败文件','删除记录','核对并导出交付清单'])assert.equal(await b(live,n).isDisabled(),true,n)
 await live.getByText(/当前处理会收尾。可以继续/).waitFor()
 await b(live,'查看文件').click()
 const failed=live.locator('tr').filter({hasText:'坏图.png'})
 assert.equal(await failed.getByRole('button',{name:'重试此文件'}).isDisabled(),true)
 assert.equal(await page.evaluate(()=>window.calls.length),0)
 console.log('PASS parked worker: four unsafe actions disabled, actual continue/cancel/view remain available; zero forbidden native calls')
 const queued=page.locator('.panel .card').filter({has:page.getByText('重启后待继续',{exact:true})})
 assert.equal((await details(ids.queued)).task.WorkerActive,false)
 assert.equal(await b(queued,'继续').isEnabled(),true);assert.equal(await b(queued,'暂停').count(),0)
 console.log('PASS pending unstarted queued record shows manual continue, not misleading pause')
 await page.evaluate(()=>window.holdControl=true)
 const cancel=b(live,'取消');await cancel.focus();await page.keyboard.press('Enter')
 await page.waitForFunction(()=>!!window.releaseControl)
 assert.equal(await cancel.isDisabled(),true);assert.equal(await b(live,'继续').isDisabled(),true)
 await cancel.evaluate(e=>e.click());await b(live,'继续').evaluate(e=>e.click())
 assert.equal(await page.evaluate(()=>window.calls.length),1)
 await page.evaluate(()=>window.releaseControl())
 x=await poll(ids.live,x=>x.task.Status==='cancelled'&&!x.workerOwned)
 assert.deepEqual([x.task.Done,x.task.Failed,x.task.Pending],[1,1,1]);assert.equal(x.task.WorkerActive,false)
 await live.getByText('已取消',{exact:true}).waitFor()
 await page.waitForFunction(()=>document.activeElement?.hasAttribute('data-task-title'))
 // The first cancellation acknowledgement can legitimately arrive while
 // the runner still owns the task. Wait for the real polling snapshot to
 // advertise released ownership, rather than assuming a fixed UI delay.
 await live.locator('button:enabled').filter({hasText:/^核对并导出交付清单$/}).waitFor()
 assert.equal(await b(live,'核对并导出交付清单').isEnabled(),true)
 await b(live,'核对并导出交付清单').focus();await page.keyboard.press('Enter')
 await dialog.getByLabel('产物记录核对结果').waitFor()
 assert.match(await dialog.getByLabel('产物记录核对结果').innerText(),/历史 SHA-256 一致\s*1/)
 assert.equal(await dialog.getByRole('checkbox').isChecked(),false)
 await page.keyboard.press('Escape');await dialog.waitFor({state:'detached'})
 assert.equal(await b(live,'核对并导出交付清单').evaluate(e=>document.activeElement===e),true)
 await b(live,'继续').focus();await page.keyboard.press('Enter')
 x=await poll(ids.live,x=>x.task.Status==='failed'&&!x.workerOwned&&x.task.Pending===0)
 assert.deepEqual([x.task.Done,x.task.Failed,x.task.Pending],[2,1,0]);assert.deepEqual(x.task.Items.map(i=>i.Attempts),[1,1,1])
 console.log('PASS duplicate cancel/continue prevented; keyboard focus restored; cancelled parked worker drains; partial review confirms 1 product; continue only pending item')
 await b(queued,'继续').focus();await page.keyboard.press('Enter')
 x=await poll(ids.queued,x=>x.task.Status==='done'&&!x.workerOwned)
 assert.equal(x.task.Items[0].Attempts,1)
 await merge.getByText('有失败',{exact:true}).waitFor()
 x=await details(ids.merge);assert.deepEqual(x.task.Items.map(i=>i.Attempts),[1,1])
 await b(merge,'查看文件').click()
 assert.equal(await merge.getByRole('button',{name:'重试此文件'}).count(),0)
 const retry=b(merge,'重试整批（按原顺序）')
 assert.equal(await retry.isEnabled(),true)
 await merge.getByText(/此任务按原文件顺序整批处理/).waitFor()
 // A forged bridge call cannot bypass the backend rule.
 await assert.rejects(call('Retry',{ID:ids.merge,Index:1}),/重试整批/)
 x=await details(ids.merge);assert.deepEqual(x.task.Items.map(i=>i.Attempts),[1,1])
 await call('repair')
 await retry.focus();await page.keyboard.press('Enter')
 x=await poll(ids.merge,x=>!x.workerOwned&&x.task.Status==='done')
 assert.deepEqual(x.task.Items.map(i=>i.Attempts),[2,2]);assert.equal(x.task.Products.length,1)
 const calls=await page.evaluate(()=>window.calls)
 assert.ok(calls.some(([op,a])=>op==='Control'&&a.Action==='retry'&&a.ID===ids.merge))
 assert.equal(calls.filter(([op,a])=>op==='Retry'&&a.ID===ids.merge).length,0)
 console.log('PASS only explicit whole retry after synthetic repair; both attempts=2, one output, actual Go rejects forged per-item call')
 const verify=await call('verify');assert.equal(verify.originals,5);assert.equal(verify.preservedProduct,true);assert.equal(verify.mergeProducts,1);assert.equal(verify.orderedPages,2);assert.match(verify.mergeSHA256,/^[a-f0-9]{64}$/)
 await page.setViewportSize({width:390,height:700});assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth))
 assert.deepEqual(errors,[]);assert.deepEqual(external,[])
 console.log('PASS real PDF page dimensions confirm order (120x100,160x140), product SHA, five source hashes (one explicit synthetic repair), prior result SHA/mtime; 390px no horizontal overflow, no external requests or page errors')
 // Real coordinator close timed out while first image was already
 // published; the denied-close acknowledgement does not reopen submission.
 const closeId=await call('beginClose')
 const closeCard=page.locator('.panel .card').filter({has:page.getByText('关闭等待夹具',{exact:true})})
 await closeCard.getByText('已暂停',{exact:true}).waitFor()
 await page.getByRole('status').filter({hasText:/后台任务正在安全收尾/}).waitFor()
 x=await details(closeId);assert.equal(x.task.ActionsFrozen,true);assert.equal(x.task.WorkerActive,true)
 for(const name of ['继续','取消','删除记录','核对并导出交付清单'])assert.equal(await b(closeCard,name).isDisabled(),true,name)
 assert.equal(await b(closeCard,'查看文件').isEnabled(),true)
 assert.equal(await b(live,'重试失败文件').isDisabled(),true)
 assert.equal(await page.getByRole('button',{name:'新建监控规则',exact:true}).isDisabled(),true)
 const forged=async()=>{
  for(const Action of ['resume','retry','delete','cancel','pause'])await assert.rejects(call('Control',{ID:closeId,Action}),/安全收尾/)
  await assert.rejects(call('Retry',{ID:closeId,Index:1}),/安全收尾/)
  await assert.rejects(call('Create'),/安全收尾/)
 }
 await forged()
 const beforeFrozenCalls=await page.evaluate(()=>window.calls.length)
 await b(closeCard,'继续').evaluate(e=>e.click());await b(closeCard,'删除记录').evaluate(e=>e.click())
 assert.equal(await page.evaluate(()=>window.calls.length),beforeFrozenCalls)
 await page.getByRole('button',{name:'文档转换',exact:true}).click()
 const submit=page.getByRole('button',{name:'合成 PDF',exact:true})
 await page.locator('#process-hint').filter({hasText:/后台任务正在安全收尾/}).waitFor()
 assert.equal(await submit.isDisabled(),true)
 await submit.evaluate(e=>e.click());assert.equal(await page.evaluate(()=>window.calls.length),beforeFrozenCalls)
 console.log('PASS real denied close: worker active + gate frozen, conversion submit and task mutations disabled; forged bridge actions refused by Go')
 // After worker drain, the controlled final index flush is still held:
 // ActionsFrozen remains true even though WorkerActive is false.
 await call('releaseWorker')
 x=await details(closeId);assert.equal(x.task.WorkerActive,false);assert.equal(x.task.ActionsFrozen,true);assert.equal(x.task.Done,1);assert.equal(x.task.Pending,1)
 assert.equal(await submit.isDisabled(),true)
 await page.getByRole('button',{name:'任务中心',exact:true}).click()
 await closeCard.getByText('已暂停',{exact:true}).waitFor()
 await page.getByRole('status').filter({hasText:/后台任务正在安全收尾/}).waitFor()
 for(const name of ['继续','取消','删除记录','核对并导出交付清单'])assert.equal(await b(closeCard,name).isDisabled(),true,name)
 await forged()
 console.log('PASS worker already stopped, actual final index flush held: task/UI remain frozen, no new work')
 await call('releaseIndex')
 x=await details(closeId);assert.equal(x.task.WorkerActive,false);assert.equal(x.task.ActionsFrozen,false);assert.equal(x.task.Pending,1);assert.equal(x.task.Items[1].Attempts,0)
 await closeCard.locator('button:enabled').filter({hasText:/^继续$/}).waitFor()
 await b(closeCard,'继续').focus();await page.keyboard.press('Enter')
 x=await poll(closeId,x=>x.task.Status==='done'&&!x.workerOwned)
 assert.deepEqual(x.task.Items.map(i=>i.Attempts),[1,1])
 await page.getByRole('button',{name:'文档转换',exact:true}).click()
 await page.locator('button:enabled').filter({hasText:/^合成 PDF$/}).waitFor()
 // A failed read of the accepting method is not permission to submit.
 await page.evaluate(()=>window.queueGateFail=true)
 await page.locator('#process-hint').filter({hasText:/暂时无法确认后台任务/}).waitFor()
 assert.equal(await submit.isDisabled(),true)
 await page.evaluate(()=>window.queueGateFail=false)
 await page.locator('button:enabled').filter({hasText:/^合成 PDF$/}).waitFor()
 await submit.focus();await page.keyboard.press('Enter')
 await page.waitForFunction(()=>!!window.created?.ID)
 const newID=await page.evaluate(()=>window.created.ID)
 x=await poll(newID,x=>x.task.Status==='done'&&!x.workerOwned)
 assert.equal(x.task.Products.length,1);assert.equal(x.task.Products[0].Pages,2)
 const closingProof=await call('verifyClosing')
 assert.deepEqual(closingProof,{closedProductPreserved:true,newProducts:1,newPages:2,originalSHA:5})
 const allCalls=await page.evaluate(()=>window.calls)
 assert.equal(allCalls.filter(([op])=>op==='Create').length,1)
 assert.deepEqual(errors,[]);assert.deepEqual(external,[])
 console.log('PASS acknowledged close resumes controls only after worker + final flush; pending file manual resume; bridge read error fails closed, one explicit two-page image conversion after recovery, original/prior products SHA and mtime intact')
 console.log(JSON.stringify({passedGroups:8,controlCalls:allCalls,realGo:true,syntheticOnly:true,externalRequests:0,pageErrors:0,verify,closingProof}))
 }finally{if(browser)await browser.close();child.stdin.end();await done}
}
main().catch(e=>{console.error(e);process.exitCode=1})
