// Build the production UI and the test-only Go presetdriver. See docs/desktop-conversion-presets.md.
// Wails dialogs/events are fixtures; preset storage and queued image processing are real Go.
const assert = require('node:assert/strict'), fs = require('node:fs/promises'), path = require('node:path')
const os = require('node:os'), http = require('node:http'), { createHash } = require('node:crypto')
const { execFile }=require('node:child_process')
const { chromium }=require(process.env.DOCTRANS_PLAYWRIGHT_MODULE || 'playwright')
const root=path.resolve(process.argv[2]||'frontend/dist'), driver=process.env.DOCTRANS_PRESET_DRIVER
const before=process.argv.includes('--baseline')
const hash=b=>createHash('sha256').update(b).digest('hex')
async function main(){
  assert.ok(driver,'Build and set DOCTRANS_PRESET_DRIVER')
  const tmp=await fs.mkdtemp(path.join(os.tmpdir(),'doctrans-preset-check-'))
  const file=path.join(tmp,'conversion-presets.json')
  function call(request){
    return new Promise((resolve,reject)=>{
      const proc=execFile(driver,[tmp],(e,out)=>{if(e)return reject(e);try{const r=JSON.parse(out);r.error?reject(Error(r.error)):resolve(r.value)}catch(ex){reject(ex)}})
      proc.stdin.end(JSON.stringify(request))
    })
  }
  const srv=http.createServer(async(req,res)=>{
    try{
      if(req.method!=='GET')throw Error()
      const pathname=decodeURIComponent(new URL(req.url,'http://localhost').pathname)
      const f=path.resolve(root,'.'+(pathname==='/'?'/index.html':pathname));if(!f.startsWith(root+path.sep))throw Error()
      res.setHeader('Content-Type',({'.html':'text/html; charset=utf-8','.js':'application/javascript','.css':'text/css','.mjs':'application/javascript'})[path.extname(f)]||'application/octet-stream')
      res.end(await fs.readFile(f))
    }catch{res.writeHead(404);res.end()}
  })
  let browser
  try{
    await call({Op:'init'})
    const original=await Promise.all(['上午原件.png','下午原件.png'].map(n=>fs.readFile(path.join(tmp,n)).then(hash)))
    await new Promise((ok,fail)=>srv.once('error',fail).listen(0,'127.0.0.1',ok))
    const origin='http://127.0.0.1:'+srv.address().port
    browser=await chromium.launch({executablePath:process.env.DOCTRANS_CHROMIUM||undefined,headless:true,args:['--no-sandbox','--disable-dev-shm-usage']})
    const context=await browser.newContext({viewport:{width:1100,height:820},serviceWorkers:'block'})
    const denied=[],errors=[],calls=[]
    await context.route('**/*',r=>{if(r.request().url().startsWith(origin+'/')&&r.request().method()==='GET')return r.continue();denied.push(r.request().url());return r.abort()})
    await context.exposeFunction('presetFixtureCall',async q=>{calls.push(q);return call(q)})
    await context.addInitScript(()=>{
      const S=window.demo={id:0,next:1,cancel:false,picks:0,submits:[],receipt:null}
      const names=['上午原件.png','下午原件.png','扫描件.pdf']
      window.go={main:{App:{
        Settings:async()=>({Mode:'quick',Dark:false}),Save:async()=>{},
        ConversionPresets:()=>window.presetFixtureCall({Op:'read'}),
        ChangeConversionPreset:(Action,Revision,Preset)=>window.presetFixtureCall({Op:'change',Action,Revision,Preset}),
        Pick:async()=>{S.picks++;return S.id=S.next},
        Tasks:async()=>S.id?[{ID:S.id,Name:names[S.id-1],Status:'done',Count:1,Bytes:1200,Errors:0,Skipped:0,ByKind:{[S.id===3?'PDF':'图片']:1}}]:[],
        Page:async()=>[{Path:'R:\\合成用户夹具\\'+names[S.id-1],Kind:S.id===3?'PDF':'图片',Size:1200,Detail:''}],
        CreateBatchTask:async(ID,Spec)=>{S.submits.push({ID,Spec});if(S.cancel)return {ID:''};return S.receipt=await window.presetFixtureCall({Op:'submit',ID,Spec})},
        BatchTasks:async()=>S.receipt?[S.receipt]:[],WatchRules:async()=>[],WatchHistory:async()=>[],FulltextStats:async()=>({Docs:0,Pages:0,Chars:0}),
        OcrStatus:async()=>({Ready:false,Message:'OCR 组件未就绪（合成）'})
      }}}
      window.runtime={EventsOn:()=>()=>{},OnFileDrop(){},OnFileDropOff(){}}
    })
    const page=await context.newPage();page.setDefaultTimeout(7500);page.on('pageerror',e=>errors.push(String(e)))
    const btn=s=>page.getByRole('button',{name:s,exact:true}), label=s=>page.getByLabel(s)
    const open=async txt=>{const l=page.locator('details').filter({has:page.locator('summary',{hasText:new RegExp('^'+txt+'$')})}).first();if(await l.getAttribute('open')===null)await l.locator('summary').first().click()}
    const status=async text=>page.getByText(text,{exact:false}).first().waitFor()
    const pick=async id=>{await page.evaluate(id=>window.demo.next=id,id);await btn('选择文件').click();await page.getByText(['上午原件.png','下午原件.png','扫描件.pdf'][id-1],{exact:true}).first().waitFor()}
    const image=async()=>{await label('处理方式').selectOption('process');await open('调整参数')}
    const set=async()=>{await label('输出格式').selectOption('jpeg');await label('JPG 质量').fill('86');await label('缩放 %').fill('50');await label('DPI').selectOption('150');await label('转灰度').check()}
    const get=async()=>[await label('输出格式').inputValue(),await label('JPG 质量').inputValue(),await label('缩放 %').inputValue(),await label('DPI').inputValue(),await label('转灰度').isChecked()]
    const real=['jpeg','86','50','150',true]
    const start=async()=>{await page.goto(origin);await btn('选择文件').waitFor()}
    const save=async n=>{await label('新方案名称').fill(n);await btn('保存为新方案').click();await status('已保存「'+n+'」。')}
    await start();await pick(1);await image();await set();assert.deepEqual(await get(),real)
    if(before){
      assert.equal(await page.getByText('我的转换方案',{exact:true}).count(),0)
      await page.reload();await pick(2);await image()
      assert.deepEqual(await get(),['keep','92','100','0',false])
      console.log('BASELINE reproduced: edited JPEG-quality86-scale50-DPI150-gray for batch 1; reopening for batch 2 lost all five settings.')
    }else{
      await open('我的转换方案');await save('邮件副本')
      assert.equal((await page.evaluate(()=>window.demo.submits)).length,0)
      const data=JSON.parse(await fs.readFile(file,'utf8'))
      assert.deepEqual(Object.keys(data.items[0]).sort(),['image','name','tool'])
      assert.equal(data.items[0].image.Scale,50)
      assert.ok(!JSON.stringify(data).includes('原件.png'))
      console.log('PASS saved only active image parameters natively, no implicit work or paths')
      await label('缩放 %').fill('60');await label('新方案名称').fill('邮件副本');await btn('保存为新方案').click();await status('已有同名方案')
      await btn('用当前参数替换').click();await btn('取消').click()
      assert.equal((await call({Op:'read'})).items[0].image.Scale,50)
      await btn('用当前参数替换').click();await btn('确认替换').click();await status('已保存「邮件副本」。')
      assert.equal((await call({Op:'read'})).items[0].image.Scale,60)
      await label('缩放 %').fill('50');await btn('用当前参数替换').click();await btn('确认替换').click();await page.waitForFunction(()=>window.document.querySelector('[role=status]')?.textContent?.includes('已保存')??false)
      assert.equal((await call({Op:'read'})).items[0].image.Scale,50)
      console.log('PASS same-name create rejected, replace needs separate confirmation, cancel unchanged')
      await start();await pick(2);await open('我的转换方案');await label('已存方案').selectOption('邮件副本')
      assert.equal(await label('处理方式').inputValue(),'')
      await btn('套用方案').click();await status('已套用「邮件副本」');assert.deepEqual(await get(),real)
      assert.equal(await page.evaluate(()=>window.demo.submits.length),0)
      await page.evaluate(()=>window.demo.cancel=true);await btn('处理图片').click()
      assert.equal(calls.filter(q=>q.Op==='submit').length,0)
      await page.evaluate(()=>window.demo.cancel=false);await btn('处理图片').click()
      await page.waitForFunction(()=>window.demo.receipt?.Status==='done')
      assert.deepEqual(calls.filter(q=>q.Op==='submit').map(q=>q.ID),[2])
      const r=await page.evaluate(()=>window.demo.receipt)
      assert.equal(path.basename(r.Items[0].Path),'下午原件.png')
      const product=await fs.readFile(r.Items[0].OutputPath)
      assert.equal(product.readUInt16BE(0),0xffd8)
      const sof=product.indexOf(Buffer.from([0xff,0xc0]));assert.ok(sof>=0)
      assert.equal(product.readUInt16BE(sof+5),40);assert.equal(product.readUInt16BE(sof+7),70)
      assert.deepEqual(await Promise.all(['上午原件.png','下午原件.png'].map(n=>fs.readFile(path.join(tmp,n)).then(hash))),original)
      console.log('PASS restart, apply does not run; cancelled dialog wrote no task; second input alone converted to real 70×40 JPEG; both originals byte-identical')
      await start();await pick(3);await open('我的转换方案');await label('已存方案').selectOption('邮件副本');await btn('套用方案').click()
      assert.equal(await btn('处理图片').isDisabled(),true);await status('图片处理仅接受图片')
      await label('处理方式').selectOption('ocr');await open('调整参数');await label('扫描 DPI').selectOption('600');await save('识别扫描件');assert.equal(await btn('识别为 PDF').isDisabled(),true)
      await btn('移除方案').click();await btn('取消').click();assert.equal((await call({Op:'read'})).items.length,2)
      console.log('PASS wrong input type and unavailable OCR still block; cancelling remove preserved both presets')
      const live=await call({Op:'read'});await call({Op:'change',Action:'create',Revision:live.revision,Preset:{name:'新会话',tool:'table',table:{Format:'csv',Deskew:false}}})
      await label('新方案名称').fill('草稿保留');await btn('保存为新方案').click();await status('方案已变更')
      assert.equal(await label('新方案名称').inputValue(),'草稿保留');await btn('刷新方案').click();await label('已存方案').selectOption('新会话');await btn('移除方案').click();await btn('确认移除').click();await status('已移除方案')
      assert.equal((await call({Op:'read'})).items.length,2)
      console.log('PASS stale revision refused; draft retained, refresh and explicit removal succeeded')
      await fs.writeFile(file,'{synthetic damage')
      await start();await open('我的转换方案');await status('上次修改前的备份')
      assert.equal(await btn('保存为新方案').count(),0)
      await btn('从备份恢复').click();await btn('取消').click();assert.equal(await fs.readFile(file,'utf8'),'{synthetic damage')
      await btn('从备份恢复').click();await btn('确认恢复').click();await status('方案列表已恢复')
      const backup=(await fs.readdir(tmp)).filter(n=>n.startsWith('conversion-presets-unreadable-'))
      assert.equal(backup.length,1);assert.equal(await fs.readFile(path.join(tmp,backup[0]),'utf8'),'{synthetic damage')
      assert.equal((await call({Op:'read'})).items.length,3)
      console.log('PASS corrupt catalog read-only; only explicit recovery restored verified backup and retained exact unreadable bytes')
      await page.setViewportSize({width:375,height:745});await label('已存方案').selectOption('邮件副本');await btn('套用方案').focus();await page.keyboard.press('Enter');await status('已套用「邮件副本」')
      assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1))
      assert.equal(calls.filter(q=>q.Op==='submit').length,1)
      console.log('PASS keyboard apply at 375px, no horizontal overflow or extra queue submissions')
    }
    assert.deepEqual(denied,[]);assert.deepEqual(errors,[])
    console.log('Zero external requests / page errors')
  }finally{if(browser)await browser.close();await new Promise(ok=>srv.listening?srv.close(ok):ok());await fs.rm(tmp,{recursive:true,force:true})}
}
main().catch(e=>{console.error(e);process.exitCode=1})
