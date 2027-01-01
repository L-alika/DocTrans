// Production Vue + actual Go queue/PDFium comparison over test-only stdio.
const assert=require('node:assert/strict'),fs=require('node:fs/promises'),path=require('node:path')
const {spawn,execFileSync}=require('node:child_process'),{createInterface}=require('node:readline')
const {chromium}=require(process.env.DOCTRANS_PLAYWRIGHT_MODULE||'playwright')
const root=path.resolve(process.argv[2]||path.join(__dirname,'../dist'))
function ppm(b){
 const h=b.subarray(0,150).toString('latin1').match(/^P6\s+(\d+)\s+(\d+)\s+255\n/)
 assert.ok(h,'bad PPM');const w=Number(h[1]),ht=Number(h[2]),p=b.subarray(h[0].length);assert.equal(p.length,w*ht*3);return {w,h:ht,p}
}
function diff(a,b){
 let same=0,different=0
 for(let y=0;y<Math.max(a.h,b.h);y++)for(let x=0;x<Math.max(a.w,b.w);x++){
  const pa=x<a.w&&y<a.h,pb=x<b.w&&y<b.h;if(!pa&&!pb)continue;if(pa!==pb){different++;continue}
  const i=(y*a.w+x)*3,j=(y*b.w+x)*3
  if(a.p[i]!==b.p[j]||a.p[i+1]!==b.p[j+1]||a.p[i+2]!==b.p[j+2])different++;else same++
 }
 return {different,total:same+different}
}
async function main(){
 const proc=spawn(path.resolve(process.argv[3]),['-test.run=^TestPDFCompareBrowserFixture$'],{env:{...process.env,DOCTRANS_SYNTHETIC_COMPARE_BRIDGE:'1'},stdio:['pipe','pipe','inherit']})
 const lines=createInterface({input:proc.stdout}),pending=new Map();let seq=0,browser,page
 const done=new Promise((resolve,reject)=>{const die=e=>{for(const q of pending.values())q.reject(e);pending.clear();reject(e)};proc.once('error',die);proc.once('exit',n=>n===0?resolve():die(Error('fixture exit '+n)))})
 lines.on('line',line=>{
  if(line.startsWith('COMPARE_REPLY ')){const msg=JSON.parse(line.slice(14)),q=pending.get(msg.seq);pending.delete(msg.seq);msg.error?q.reject(Error(msg.error)):q.resolve(msg.value)}
  else if(line.startsWith('COMPARE_PROGRESS ')&&page){const event=JSON.parse(line.slice(17));void page.evaluate(v=>window.fixtureEvents?.['pdf-compare-step']?.(v),event).catch(()=>{})}
 })
 const call=(Op,args={})=>new Promise((resolve,reject)=>{const Seq=++seq;pending.set(Seq,{resolve,reject});proc.stdin.write(JSON.stringify({Seq,Op,...args})+'\n')})
 try{
  browser=await chromium.launch({headless:true,...(process.env.DOCTRANS_CHROMIUM?{executablePath:process.env.DOCTRANS_CHROMIUM}:{})})
  page=await browser.newPage({viewport:{width:1160,height:820}})
  const origin='http://doctrans.test',outbound=[],errors=[]
  page.setDefaultTimeout(25000);page.on('pageerror',e=>errors.push(e.message))
  await page.route('**/*',async route=>{
   const u=new URL(route.request().url());if(route.request().method()!=='GET'||u.origin!==origin){outbound.push(u.href);return route.abort()}
   const local=path.resolve(root,'.'+(u.pathname==='/'?'/index.html':decodeURIComponent(u.pathname)));if(!local.startsWith(root+path.sep))return route.abort()
   await route.fulfill({body:await fs.readFile(local),contentType:({'.html':'text/html; charset=utf-8','.css':'text/css','.js':'application/javascript','.svg':'image/svg+xml'})[path.extname(local)]||'application/octet-stream'})
  })
  await page.exposeFunction('compareFixtureCall',call)
  await page.addInitScript(()=>{
   const f=window.compareFixtureCall
   window.fixtureEvents={};window.compareCalls={reports:[],previews:[],cancel:[],unwanted:0}
   window.go={main:{App:{
    Settings:async()=>({Mode:'quick',Dark:false}),Save:async()=>{},Tasks:()=>f('Tasks'),Pick:()=>f('Pick'),Page:(ID,Offset)=>f('Page',{ID,Offset}),Move:(ID,Index,Delta)=>f('Move',{ID,Index,Delta}),
    RunPDFComparison:async(ID,Start,Expected,Token)=>{window.compareCalls.reports.push({ID,Start,Expected,Token});const r=await f('RunPDFComparison',{ID,Start,Expected,Token});window.compareReport=r;return r},
    PreviewPDFComparison:async(ID,Position,Version,Token)=>{window.compareCalls.previews.push({ID,Position,Version,Token});const p=await f('PreviewPDFComparison',{ID,Position,Version,Token});window.comparePreview=p;return p},
    CancelPDFComparison:async Token=>{const v=await f('CancelPDFComparison',{Token});window.compareCalls.cancel.push({Token,accepted:v});return v},
    CreateBatchTask:async()=>{window.compareCalls.unwanted++;throw Error('must not create conversion')},PickDirectory:async()=>{window.compareCalls.unwanted++;throw Error('no output')},
    BatchTasks:async()=>[],WatchRules:async()=>[],WatchHistory:async()=>[]
   }}}
   window.runtime={EventsOn:(name,cb)=>{window.fixtureEvents[name]=cb;return()=>delete window.fixtureEvents[name]},OnFileDrop(){},OnFileDropOff(){}}
  })
  const btn=n=>page.getByRole('button',{name:n,exact:true}),tool=page.getByLabel('处理方式'),modal=page.getByRole('dialog',{name:'PDF 视觉对比'})
  const choose=async(mode,count)=>{
   await call('pickMode',{Mode:mode});const old=await page.evaluate(()=>window.go.main.App.Tasks()).then(x=>x.length).catch(()=>0);await btn('选择文件').click()
   await page.waitForFunction(async ({old,count})=>{
    const tasks=await window.go.main.App.Tasks(),last=tasks.at(-1)
    const select=document.querySelector('select[aria-label="当前批次"]')
    return tasks.length>old&&last.Status==='done'&&(!select||select.value===String(last.ID))&&document.querySelector('.source-caption p')?.innerText.includes('已扫描 · '+count+' 个文件')
   },{old,count})
   await tool.selectOption('compare')
  }
  const open=async()=>{await btn('开始视觉对比').click();await modal.waitFor()}
  const awaitPreview=async position=>{await page.waitForFunction(position=>window.comparePreview?.Row.Position===position&&document.querySelector('.status-text')?.innerText.includes('预览已就绪'),position)}
  const pickPosition=async n=>{await modal.getByLabel('选择对比位置').selectOption(String(n));await awaitPreview(n)}
  await page.goto(origin)
  await choose('one',1);assert.equal(await btn('开始视觉对比').isDisabled(),true)
  await choose('mixed',2);assert.equal(await btn('开始视觉对比').isDisabled(),true)
  await choose('three',3);assert.equal(await btn('开始视觉对比').isDisabled(),true)
  console.log('PASS 1: actual picker/queue guard requires exactly two PDFs; no conversion submission')
  await choose('pair',2)
  await tool.selectOption('merge')
  await btn('查找工具').click();await page.getByRole('dialog',{name:'查找工具'}).waitFor()
  await page.getByLabel('按名称或用途').fill('PDF对照');await page.locator('dialog[open] button[data-tool="compare"]').click()
  assert.equal(await tool.inputValue(),'compare');assert.equal(await page.evaluate(()=>window.compareCalls.reports.length),0)
  await open();await awaitPreview(2)
  assert.equal(await page.locator('.find-tool').isDisabled(),true)
  await modal.getByRole('button',{name:'关闭',exact:true}).focus()
  const beforeModalPicks=await call('Tasks'),counts=await page.evaluate(()=>[window.compareCalls.reports.length,window.compareCalls.previews.length])
  await page.keyboard.press('Control+k');await page.keyboard.press('Control+o')
  assert.equal(await page.locator('dialog[open]').count(),1);assert.equal((await call('Tasks')).length,beforeModalPicks.length)
  await call('pickMode',{Mode:'one'});const bg=await call('Pick')
  await page.waitForFunction(async bg=>(await window.go.main.App.Tasks()).some(t=>t.ID===bg&&t.Status==='done'),bg)
  await page.evaluate(bg=>window.fixtureEvents['scan-added'](bg),bg)
  await page.waitForFunction(()=>document.querySelector('select[aria-label="当前批次"]')?.options.length>=5)
  assert.equal(await page.locator('select[aria-label="当前批次"]').inputValue(),String(beforeModalPicks.at(-1).ID))
  assert.deepEqual(await page.evaluate(()=>[window.compareCalls.reports.length,window.compareCalls.previews.length]),counts)
  console.log('PASS shared Finder entry selects only compare; Ctrl+K/Ctrl+O and background scan do not change active comparison sources or trigger work')
  const r=await page.evaluate(()=>window.compareReport)
  assert.deepEqual(r.Rows.map(x=>x.Status),['same','different','same','geometry','geometry','geometry','limited','same','candidate-only'])
  assert.equal(r.BaseName,'基准.pdf');assert.equal(r.CandidateName,'待核对.pdf');assert.ok(!JSON.stringify(r).includes('/workspace/')&&!JSON.stringify(r).includes('\\workspace\\'))
  const img=modal.getByAltText('红色突出当前页可见抽样差异');await img.waitFor()
  await page.waitForFunction(()=>{const i=document.querySelector('.difference img');return i?.complete&&i.naturalWidth>0&&i.naturalWidth<=900})
  await modal.getByRole('button',{name:'并排原样'}).click();await modal.getByAltText('基准 PDF 当前页的静态抽样预览').waitFor()
  console.log('PASS 2: real Go report enters actual modal, stamp heatmap and paired PNG previews')
  for(const width of [780,390]){await page.setViewportSize({width,height:700});assert.ok(await modal.evaluate(d=>d.scrollWidth<=d.clientWidth+1),'overflow '+width)}
  await page.setViewportSize({width:1160,height:820});console.log('PASS 3: compare modal stays within compact viewport at 780 and 390px')
  await modal.getByRole('button',{name:'全部位置'}).click();await pickPosition(4)
  const rotate=await page.evaluate(()=>window.comparePreview.Row);assert.equal(rotate.Status,'geometry');assert.equal(rotate.ChangedPixels,0);assert.equal(rotate.Candidate.Rotation,180)
  await pickPosition(5);const geom=await page.evaluate(()=>window.comparePreview.Row);assert.equal(geom.ChangedPixels,64512);assert.equal(geom.ComparedPixels,387072)
  await pickPosition(9);assert.equal(await modal.getByAltText('基准 PDF 当前页的静态抽样预览').count(),0)
  assert.ok(await modal.getByText('此位置没有可用基准页预览').count()>0);assert.ok(await modal.getByRole('button',{name:'突出差异'}).isDisabled())
  console.log('PASS 4: geometry, exact union-area count, trailing missing page and no pretend diff')
  if(process.env.DOCTRANS_COMPARE_POPPLER==='1'){
   const src=await call('fixtures'),measured=[]
   for(const n of [1,2,3,4,5,6,8]){
    const row=r.Rows[n-1],images=[]
    for(const k of ['base','candidate']){
     const prefix=path.join(src.readback,k+'-'+n);execFileSync('pdftoppm',['-cropbox','-r',String(row.DPI),'-f',String(n),'-l',String(n),'-singlefile',src[k],prefix])
     images.push(ppm(await fs.readFile(prefix+'.ppm')))
    }
    const d=diff(...images);measured.push({page:n,...d});if([1,3,4,8].includes(n))assert.equal(d.different,0);else assert.ok(d.different>0)
    if(n===5){assert.equal(d.different,64512);assert.equal(d.total,387072)}
   }
   const texts=['base','candidate'].map(k=>execFileSync('pdftotext',['-f','3','-l','3',src[k],'-'],{encoding:'utf8'}))
   assert.notEqual(texts[0],texts[1]);assert.match(texts[0],/Original invisible text/);assert.match(texts[1],/Modified invisible text/)
   console.log('PASS 5: independent Poppler page readback and invisible-text difference',JSON.stringify(measured))
  }
  await modal.getByRole('button',{name:'关闭',exact:true}).click()
  await modal.waitFor({state:'detached'});assert.equal(await btn('开始视觉对比').evaluate(e=>document.activeElement===e),true)
  await btn('上移 待核对.pdf').click()
  await page.waitForFunction(()=>document.querySelector('[data-file-index="0"] .file-path summary')?.innerText==='待核对.pdf')
  await open();await awaitPreview(2)
  let swapped=await page.evaluate(()=>window.compareReport)
  assert.equal(swapped.BaseName,'待核对.pdf');assert.equal(swapped.CandidateName,'基准.pdf');assert.equal(swapped.Rows.at(-1).Status,'base-only')
  await modal.getByRole('button',{name:'关闭',exact:true}).click()
  await btn('上移 基准.pdf').click()
  await page.waitForFunction(()=>document.querySelector('[data-file-index="0"] .file-path summary')?.innerText==='基准.pdf')
  await open();await awaitPreview(2)
  assert.equal(await page.evaluate(()=>window.compareReport.Version),r.Version)
  console.log('PASS 6: real file-order controls reverse basis and missing-page meaning; restoring order restores exact version')
  await call('mutate');await modal.getByLabel('选择对比位置').selectOption('4')
  await modal.getByRole('alert').waitFor();assert.match(await modal.getByRole('alert').innerText(),/已改变/)
  assert.equal(await modal.locator('.results').count(),0);assert.equal(await modal.locator('img').count(),0)
  await modal.getByRole('button',{name:'重新从第 1 页对比'}).click();await awaitPreview(1)
  assert.notEqual((await page.evaluate(()=>window.compareReport.Version)),r.Version);await modal.getByRole('button',{name:'关闭',exact:true}).click()
  console.log('PASS 7: same-size/mtime modification cannot display stale-version images; explicit repeat works')
  await choose('many',2);await open();await awaitPreview(1);const many=await page.evaluate(()=>window.compareReport)
  assert.equal(many.End,100);assert.equal(many.NextStart,101)
  await modal.getByRole('button',{name:'继续第 101 页起'}).click();await awaitPreview(101)
  const second=await page.evaluate(()=>window.compareReport),calls=await page.evaluate(()=>window.compareCalls.reports)
  assert.equal(second.Start,101);assert.equal(second.End,102);assert.equal(second.NextStart,0);assert.equal(calls.at(-1).Expected,many.Version)
  await modal.getByRole('button',{name:'关闭',exact:true}).click();console.log('PASS 8: actual continuation reuses identical source version, first and final segments exact')
  await choose('slow',2);await open();await modal.getByText(/正在比对第/).waitFor();await modal.getByRole('button',{name:'取消本次读取'}).click()
  await modal.getByRole('alert').waitFor();assert.match(await modal.getByRole('alert').innerText(),/已取消/);assert.equal(await modal.locator('.results').count(),0)
  const cc=await page.evaluate(()=>window.compareCalls);assert.equal(cc.cancel.at(-1).Token,cc.reports.at(-1).Token);assert.equal(cc.cancel.at(-1).accepted,true)
  await modal.getByRole('button',{name:'关闭',exact:true}).click()
  await choose('pair',2);await open();await awaitPreview(1);await modal.getByRole('button',{name:'关闭',exact:true}).click()
  assert.equal(await page.evaluate(()=>window.compareCalls.unwanted),0);assert.equal(await call('verify'),'source hashes and directory contents verified')
  assert.deepEqual(outbound,[]);assert.deepEqual(errors,[])
  console.log('PASS 9: cancellation bound to current request; later comparison works; no results written, external requests, or browser errors')
 }finally{if(browser)await browser.close();proc.stdin.end();await done;lines.close()}
}
main().catch(e=>{console.error(e);process.exitCode=1})
