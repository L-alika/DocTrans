// Production Vue + actual Go Scanner/Queue/RunQc via stdio fixture.
// Usage: node desktop-qc.browser.cjs [dist] [Go test binary]
// DOCTRANS_QC_POPPLER=1 adds independent installed Poppler readback.
const assert=require('node:assert/strict'), fs=require('node:fs/promises'), path=require('node:path')
const {spawn,execFileSync}=require('node:child_process')
const {createInterface}=require('node:readline')
const {chromium}=require(process.env.DOCTRANS_PLAYWRIGHT_MODULE || 'playwright')
const root=path.resolve(process.argv[2]||path.join(__dirname,'../dist'))
async function main(){
 const proc=spawn(path.resolve(process.argv[3]),['-test.run=^TestQcBrowserFixture$'],{env:{...process.env,DOCTRANS_SYNTHETIC_QC_BRIDGE:'1'},stdio:['pipe','pipe','inherit']})
 const lines=createInterface({input:proc.stdout}),queue=[]
 const done=new Promise((resolve,reject)=>{
  const die=e=>{while(queue.length)queue.shift().reject(e);reject(e)}
  proc.once('error',die);proc.once('exit',c=>c===0?resolve():die(Error('fixture exit '+c)))
 })
 lines.on('line',line=>{
  if(!line.startsWith('QC_REPLY '))return
  const q=queue.shift(),msg=JSON.parse(line.slice(9));msg.error?q.reject(Error(msg.error)):q.resolve(msg.value)
 })
 const call=(Op,args={})=>new Promise((resolve,reject)=>{queue.push({resolve,reject});proc.stdin.write(JSON.stringify({Op,...args})+'\n')})
 let browser
 try{
  browser=await chromium.launch({headless:true,...(process.env.DOCTRANS_CHROMIUM?{executablePath:process.env.DOCTRANS_CHROMIUM}:{})})
  const page=await browser.newPage({viewport:{width:1050,height:760}})
  const origin='http://doctrans.test',unexpected=[],errors=[]
  page.setDefaultTimeout(20000)
  page.on('pageerror',e=>errors.push(e.message))
  await page.route('**/*',async route=>{
   const u=new URL(route.request().url())
   if(route.request().method()!=='GET'||u.origin!==origin){unexpected.push(u.href);return route.abort()}
   const local=path.resolve(root,'.'+(u.pathname==='/'?'/index.html':decodeURIComponent(u.pathname)))
   if(!local.startsWith(root+path.sep))return route.abort()
   await route.fulfill({body:await fs.readFile(local),contentType:({'.html':'text/html; charset=utf-8','.css':'text/css','.js':'application/javascript','.svg':'image/svg+xml'})[path.extname(local)]||'application/octet-stream'})
  })
  await page.exposeFunction('qcFixtureCall',call)
  await page.addInitScript(()=>{
   const f=window.qcFixtureCall
   window.go={main:{App:{
    Settings:async()=>({Mode:'archive',Dark:false}), Save:async()=>{}, Tasks:()=>f('Tasks'),
    Pick:()=>f('Pick'), Page:(ID,Offset)=>f('Page',{ID,Offset}),
    RunQc:async(ID,Options)=>{const r=await f('RunQc',{ID,Options});window.qcLast=r;return r},
    BatchTasks:async()=>[], WatchRules:async()=>[], WatchHistory:async()=>[]
   }}}
   window.runtime={EventsOn(){return ()=>{}},OnFileDrop(){},OnFileDropOff(){}}
  })
  const btn=s=>page.getByRole('button',{name:s,exact:true}), text=s=>page.getByText(s,{exact:false})
  await page.goto(origin); await btn('选择文件').click()
  const run=btn('生成质检报告')
  await run.waitFor();await page.waitForFunction(()=>!document.querySelector('.submit-line .primary').disabled)
  await page.getByText('调整参数',{exact:true}).click()
  const limit=page.getByLabel('每份逐页上限')
  await limit.fill('1');await run.click()
  await text('1/11 页完成整页空白采样').waitFor()
  assert.equal(await page.getByText('全部通过',{exact:true}).count(),0)
  const partial=await page.evaluate(()=>window.qcLast)
  assert.equal(partial.Total,2);assert.equal(partial.Warn,2)
  assert.ok(!partial.Files.flatMap(f=>f.Checks).some(c=>c.Name==='第2页 空白页'))
  console.log('PASS 1: actual archive-mode form sets MaxPages=1 and shows honestly incomplete coverage')
  await limit.fill('100');await run.click();await text('11/11 页完成整页空白采样').waitFor()
  const report=await page.evaluate(()=>window.qcLast)
  assert.equal(report.Total,2);assert.equal(report.Fail,1);assert.equal(report.Warn,1)
  const mixed=report.Files.find(f=>f.Pages===11)
  const blanks=mixed.Checks.filter(c=>c.Name.endsWith(' 空白页')&&c.Status==='FAIL').map(c=>c.Name)
  assert.deepEqual(blanks,['第2页 空白页','第4页 空白页','第7页 空白页','第8页 空白页'])
  for(const k of blanks) assert.ok(await text(k+'：').count()>0)
  assert.ok(await text('第3页 扫描质量：无法自动判定').count()>0)
  assert.ok(await text('第5页 扫描质量：不适用').count()>0)
  console.log('PASS 2: UI receives Go report locating four real blank pages and explicit mixed/vector N/A')
  const csv=await call('csv')
  assert.ok(csv.startsWith('\uFEFF'));assert.match(csv,/11\/11 页完成整页空白采样/);assert.match(csv,/第6页 分辨率","通过","300 DPI/);assert.match(csv,/第3页 扫描质量","警告","无法自动判定/)
  console.log('PASS 3: independently reads report CSV from Go-owned result folder')
  if(process.env.DOCTRANS_QC_POPPLER==='1'){
   const {Path:src,ReadbackDir}=await call('fixture'), prefix=path.join(ReadbackDir,'independent')
   execFileSync('pdftoppm',['-gray','-scale-to','800',src,prefix])
   const files=(await fs.readdir(ReadbackDir)).filter(f=>/^independent-\d+\.pgm$/.test(f)).sort()
   assert.equal(files.length,11)
   const ratios=[]
   for(const name of files){
    const b=await fs.readFile(path.join(ReadbackDir,name))
    const header=b.subarray(0,150).toString('latin1').match(/^P5\s+(\d+)\s+(\d+)\s+255\n/)
    assert.ok(header,name)
    const p=b.subarray(header[0].length);assert.equal(p.length,Number(header[1])*Number(header[2]))
    ratios.push(100*p.reduce((n,v)=>n+(v<200),0)/p.length)
   }
   for(let n=0;n<11;n++)if([1,3,6,7].includes(n))assert.equal(ratios[n],0);else assert.ok(ratios[n]>1,JSON.stringify(ratios))
   console.log('PASS 4: independent Poppler PGM whole-page nonwhite ratios',ratios.map(v=>v.toFixed(3)).join(', '))
  }
  assert.equal(await call('verify'),'source hashes unchanged');assert.deepEqual(unexpected,[]);assert.deepEqual(errors,[])
  console.log('PASS 5: synthetic source SHA-256 unchanged; no external requests or browser errors')
 }finally{if(browser)await browser.close();proc.stdin.end();await done;lines.close()}
}
main().catch(e=>{console.error(e);process.exitCode=1})
