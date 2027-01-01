// Chromium against production UI. Dialogs and Wails events are fixture-only;
// preflight and submission call the actual offline Go page-number engine.
const assert=require('node:assert/strict'),fs=require('node:fs/promises'),path=require('node:path'),os=require('node:os'),http=require('node:http')
const {execFile,execFileSync}=require('node:child_process'), {createHash}=require('node:crypto')
const {chromium}=require(process.env.DOCTRANS_PLAYWRIGHT_MODULE||'playwright')
const root=path.resolve(process.argv[2]||'frontend/dist'),driver=process.env.DOCTRANS_NUMBER_DRIVER,baseline=process.argv.includes('--baseline')
const generator=path.resolve(__dirname,'../../desktop/internal/core/testdata/page_number_fixture.py')
const sha=b=>createHash('sha256').update(b).digest('hex')
async function main(){
  if(!driver)throw Error('Set DOCTRANS_NUMBER_DRIVER to the test-only Go adapter')
  const tmp=await fs.mkdtemp(path.join(os.tmpdir(),'doctrans-number-browser-')), source=path.join(tmp,'fixture.pdf')
  execFileSync('python3',[generator,'generate',source])
  const initial=await fs.readFile(source),version=sha(initial)
  async function run(req){return new Promise((resolve,reject)=>{
    const p=execFile(driver,[tmp],(e,out)=>{if(e)return reject(e);try{const r=JSON.parse(out);r.error?reject(Error(r.error)):resolve(r.value)}catch(x){reject(x)}})
    p.stdin.end(JSON.stringify(req))
  })}
  const server=http.createServer(async(r,s)=>{
    try{
      if(r.method!=='GET')throw Error()
      const url=decodeURIComponent(new URL(r.url,'http://localhost').pathname)
      if(url==='/preview/1'){const b=await fs.readFile(source);s.setHeader('X-Document',sha(b));s.setHeader('Cache-Control','no-store');s.end(b);return}
      const f=path.resolve(root,'.'+(url==='/'?'/index.html':url));if(!f.startsWith(root+path.sep))throw Error()
      s.setHeader('Content-Type',({'.html':'text/html; charset=utf-8','.js':'application/javascript','.css':'text/css','.mjs':'application/javascript'})[path.extname(f)]||'application/octet-stream');s.end(await fs.readFile(f))
    }catch{s.writeHead(404);s.end()}
  })
  let browser
  try{
    await new Promise((ok,fail)=>server.once('error',fail).listen(0,'127.0.0.1',ok))
    const origin='http://127.0.0.1:'+server.address().port
    browser=await chromium.launch({executablePath:process.env.DOCTRANS_CHROMIUM||undefined,headless:true,args:['--no-sandbox','--disable-dev-shm-usage']})
    const ctx=await browser.newContext({viewport:{width:1150,height:820},serviceWorkers:'block'});const denied=[],errors=[],calls=[]
    await ctx.route('**/*',r=>{const req=r.request();if(req.url().startsWith(origin+'/')&&req.method()==='GET')return r.continue();denied.push(req.url());return r.abort()})
    await ctx.exposeFunction('numberFixture',async q=>{calls.push(q);return run(q)})
    await ctx.addInitScript(()=>{
      const S=window.numberTest={selected:false,cancel:false,submits:[]}
      window.go={main:{App:{
        Settings:async()=>({Mode:'quick',Dark:false}),Save:async()=>{},
        Tasks:async()=>S.selected?[{ID:1,Name:'fixture.pdf',Count:1,Status:'done',Errors:0,Skipped:0,Bytes:8192,ByKind:{PDF:1}}]:[],
        Pick:async()=>{S.selected=true;return 1},Page:async()=>[{Path:'R:\\合成\\fixture.pdf',Kind:'PDF',Size:8192,Detail:''}],
        PageNumberInfo:()=>window.numberFixture({Op:'inspect'}),
        NumberPages:async(id,Version,Opts)=>{S.submits.push({id,Version,Opts});if(S.cancel)return {Dir:''};return window.numberFixture({Op:'submit',Version,Opts})},
      }}}
      window.runtime={EventsOn:()=>()=>{},OnFileDrop(){},OnFileDropOff(){}}
    })
    const page=await ctx.newPage();page.setDefaultTimeout(10000);page.on('pageerror',x=>errors.push(String(x)))
    const btn=name=>page.getByRole('button',{name,exact:true}),field=name=>page.getByLabel(name)
    await page.goto(origin);await btn('选择文件').click();await page.getByText(' fixture.pdf'.trim(),{exact:true}).first().waitFor()
    const tool=page.getByLabel('处理方式')
    if(baseline){
      assert.equal(await tool.locator('option[value=page-numbers]').count(),0)
      assert.ok(await btn('打开页面编辑器').isEnabled())
      console.log('BASELINE one real PDF scanned: quick recommends existing editor, no PDF page-number tool or direct entry.')
    } else {
      assert.equal(await tool.locator('option[value=page-numbers]').count(),1)
      await tool.selectOption('page-numbers');await btn('设置页码').click()
      await page.getByRole('dialog').waitFor();await page.getByText('位置预览 · 编号 1').waitFor()
      const pixels=await page.locator('canvas').evaluate(c=>({w:c.width,h:c.height,ink:c.getContext('2d').getImageData(0,0,c.width,c.height).data.some((x,i)=>i%4!==3&&x<128)}))
      assert.ok(pixels.w>0&&pixels.h>0&&pixels.ink)
      assert.deepEqual(calls.map(c=>c.Op),['inspect'])
      await field('从第几页').fill('2')
      await field('到第几页').fill('5');await field('起始编号').fill('17')
      await field('字号（磅）').fill('12');await field('页脚位置').selectOption('right')
      await page.getByText('位置预览 · 编号 17').waitFor()
      await btn('后一预览页').click();await page.getByText('位置预览 · 编号 18').waitFor()
      await btn('前一预览页').click();await btn('前一预览页').click();await page.getByText('位置预览 · 本页不添加编号').waitFor()
      await field('起始编号').fill('999999');assert.ok(await btn('另存新 PDF').isDisabled());await field('起始编号').fill('17')
      console.log('PASS actual PDF.js canvas: choose range, numbering, rotated preview pages with selection-only labels; invalid sequence blocked')
      await page.evaluate(()=>window.numberTest.cancel=true);await btn('另存新 PDF').click();await page.getByText('已取消保存；原件未改动。').waitFor()
      assert.deepEqual(calls.map(c=>c.Op),['inspect'])
      assert.equal((await fs.readdir(tmp)).filter(n=>n.startsWith('DocTrans-')).length,0)
      console.log('PASS canceled folder picker created no output')
      await page.evaluate(()=>window.numberTest.cancel=false);await btn('另存新 PDF').click()
      await page.getByText('已另存 4 页编号的新 PDF（共 5 页）',{exact:false}).waitFor()
      assert.equal(calls.filter(c=>c.Op==='submit').length,1)
      assert.equal(calls.at(-1).Version,version)
      assert.deepEqual(calls.at(-1).Opts,{First:2,Last:5,Start:17,FontSize:12,Position:'right'})
      const outputDirs=(await fs.readdir(tmp)).filter(n=>n.startsWith('DocTrans-'));assert.equal(outputDirs.length,1)
      const independent=execFileSync('python3',[generator,'verify',source,path.join(tmp,outputDirs[0],'numbered.pdf'),'right','2','5','17','12'],{encoding:'utf8'})
      console.log(independent.trim());assert.equal(sha(await fs.readFile(source)),version)
      await btn('完成').click();await btn('设置页码').click();await page.getByText('位置预览 · 编号 1').waitFor()
      await page.setViewportSize({width:390,height:640})
      const scroll=await page.getByRole('dialog').evaluate(el=>({w:el.clientWidth,scroll:el.scrollWidth}))
      assert.ok(scroll.scroll<=scroll.w+1)
      const saveRect=await btn('另存新 PDF').boundingBox();assert.ok(saveRect&&saveRect.y>=0&&saveRect.y+saveRect.height<=640)
      await btn('关闭页码设置').click();assert.equal(await page.getByRole('dialog').count(),0)
      assert.equal(calls.filter(c=>c.Op==='submit').length,1)
      console.log('PASS narrow dialog no horizontal overflow; closing and reopening no unexpected writes')
      // A same-length unrelated replacement after inspection must invalidate
      // the save even if UI still has a loaded preview.
      await btn('设置页码').click();await page.getByText('位置预览 · 编号 1').waitFor()
      const changed=Buffer.from(initial);changed[5]=changed[5]===49?50:49;await fs.writeFile(source,changed)
      await btn('另存新 PDF').click();await page.getByRole('alert').filter({hasText:'源文件内容已改变'}).waitFor()
      assert.equal((await fs.readdir(tmp)).filter(n=>n.startsWith('DocTrans-')).length,1)
      await fs.writeFile(source,initial)
      console.log('PASS same-length source replacement after real preview blocked, no second output')
    }
    assert.deepEqual(denied,[]);assert.deepEqual(errors,[]);console.log('Zero external requests and page errors')
  }finally{
    if(browser)await browser.close()
    await new Promise(ok=>server.listening?server.close(ok):ok())
    await fs.rm(tmp,{recursive:true,force:true})
  }
}
main().catch(e=>{console.error(e);process.exitCode=1})
