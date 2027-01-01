// Production Vue with actual offline Go review/export backend. Only Wails
// native dialogs, clipboard events, scan list and progress are fixture bridges.
const assert=require('node:assert/strict'),fs=require('node:fs/promises'),path=require('node:path'),os=require('node:os'),http=require('node:http')
const {execFile,execFileSync}=require('node:child_process'),{createHash}=require('node:crypto')
const {chromium}=require(process.env.DOCTRANS_PLAYWRIGHT_MODULE||'playwright')
const root=path.resolve(process.argv[2]||'frontend/dist'),driver=process.env.DOCTRANS_TEXT_REVIEW_DRIVER,baseline=process.argv.includes('--baseline')
const generator=path.resolve(__dirname,'../../desktop/internal/core/testdata/text_review_fixture.py')
async function main(){
 const tmp=await fs.mkdtemp(path.join(os.tmpdir(),'doctrans-text-view-'))
 execFileSync('python3',[generator,'generate',tmp])
 const original={PDF:await fs.readFile(path.join(tmp,'fixture.pdf')),OFD:await fs.readFile(path.join(tmp,'fixture.ofd'))}
 const sha=b=>createHash('sha256').update(b).digest('hex')
 const actualHashes={PDF:sha(original.PDF),OFD:sha(original.OFD)}
 const calls=[]
 function run(req){calls.push(req);return new Promise((resolve,reject)=>{
  const p=execFile(driver,[tmp],(e,out)=>{if(e)return reject(e);try{const r=JSON.parse(out);r.error?reject(Error(r.error)):resolve(r.value)}catch(x){reject(x)}})
  p.stdin.end(JSON.stringify(req))
 })}
 const server=http.createServer(async(req,res)=>{
  try{if(req.method!=='GET')throw Error();const u=decodeURIComponent(new URL(req.url,'http://localhost').pathname),p=path.resolve(root,'.'+(u==='/'?'/index.html':u))
   if(!p.startsWith(root+path.sep))throw Error()
   res.setHeader('Content-Type',({'.html':'text/html; charset=utf-8','.js':'application/javascript','.mjs':'application/javascript','.css':'text/css'})[path.extname(p)]||'application/octet-stream')
   res.end(await fs.readFile(p))
  }catch{res.writeHead(404);res.end()}
 })
 let browser
 try{
  await new Promise((ok,fail)=>server.once('error',fail).listen(0,'127.0.0.1',ok));const origin='http://127.0.0.1:'+server.address().port
  browser=await chromium.launch({executablePath:process.env.DOCTRANS_CHROMIUM||undefined,headless:true,args:['--no-sandbox','--disable-dev-shm-usage']})
  const ctx=await browser.newContext({viewport:{width:1160,height:820},serviceWorkers:'block'});const denied=[],errors=[]
  await ctx.route('**/*',r=>{const q=r.request();if(q.url().startsWith(origin+'/')&&q.method()==='GET')return r.continue();denied.push(q.url());return r.abort()})
  await ctx.exposeFunction('reviewFixture',run)
  await ctx.addInitScript(()=>{
   const S=window.reviewFixtureState={ids:[],kind:'PDF',current:0,clipboard:[],submits:[],ocr:0,events:{},cancelFolder:false,hold:false,cancelTokens:[],exports:[],picks:0}
   S.add=k=>{const id=S.ids.length+1;S.ids.push({id,kind:k});return id}
   const kind=id=>S.ids.find(r=>r.id===id).kind
   window.go={main:{App:{
    Settings:async()=>({Mode:'quick',Dark:false}),Save:async()=>{},
    Tasks:async()=>S.ids.map(v=>({ID:v.id,Name:'夹具 '+v.id,Status:'done',Count:1,Bytes:1000,Errors:0,Skipped:0,ByKind:{[v.kind]:1}})),
    Page:async id=>[{Path:'R:\\只读夹具\\fixture.'+kind(id).toLowerCase(),Kind:kind(id),Size:1000,Detail:'合成'}],
    Pick:async()=>{S.picks++;return S.current=S.add(S.kind)},
    ReviewTextPage:(id,Page,Version)=>window.reviewFixture({Op:'read',Kind:kind(id),Page,Version}),
    CopyTextReview:async(id,Page,Version)=>{const p=await window.reviewFixture({Op:'copy',Kind:kind(id),Page,Version});if(p.Status!=='text')throw Error('没有可复制文字');S.clipboard.push(p.Text)},
    ExportTextReview:async(id,Page,Version,token)=>{
      S.exports.push({id,Page,Version,token});
      if(S.cancelFolder)return {Cancelled:true}
      if(S.hold){S.active=token;return await new Promise(resolve=>S.release=()=>resolve({Cancelled:true}))}
      return window.reviewFixture({Op:'export',Kind:kind(id),Page,Version})
    },
    CancelTextReviewExport:async(token)=>{S.cancelTokens.push(token);if(token===S.active&&S.release){S.release();return true}return false},
    OcrStatus:async()=>{S.ocr++;return {Ready:true,Message:'OCR 组件合成状态'}},
    CreateBatchTask:async(...args)=>{S.submits.push(args);throw Error('not authorized in this harness')}
   }}}
   window.runtime={EventsOn:(n,cb)=>{S.events[n]=cb;return()=>delete S.events[n]},OnFileDrop(){},OnFileDropOff(){}}
  })
  const page=await ctx.newPage();page.setDefaultTimeout(20000);page.on('pageerror',e=>errors.push(String(e)))
  const btn=s=>page.getByRole('button',{name:s,exact:true}),tool=page.getByLabel('处理方式')
  const d=page.getByRole('dialog',{name:'查看文字层'}),body=page.getByLabel('本页已有文字',{exact:true})
  const waitPage=async n=>page.getByText('物理页 '+n+' / 4',{exact:true}).waitFor()
  const select=async(k)=>{await page.evaluate(k=>window.reviewFixtureState.kind=k,k);await btn('选择文件').click();await page.getByText('fixture.'+k.toLowerCase(),{exact:true}).first().waitFor()}
  const open=async()=>{await tool.selectOption('text-review');await btn('查看已有文字').click();await d.waitFor();await waitPage(1);await body.waitFor()}
  const neutral=async()=>assert.deepEqual(await page.evaluate(()=>[window.reviewFixtureState.submits.length,window.reviewFixtureState.ocr]),[0,0])
  const outputs=async()=>(await fs.readdir(tmp)).filter(n=>n.startsWith('DocTrans-'))
  const all=async()=>page.getByLabel('导出范围').selectOption('all')
  const single=async()=>page.getByLabel('导出范围').selectOption('current')
  async function verifyDir(k,n,old){
    const out=(await outputs()).filter(v=>!old.includes(v));assert.equal(out.length,1)
    const file=path.join(tmp,out[0],n?'page-'+String(n).padStart(4,'0')+'.txt':'text-layer.txt')
    console.log(execFileSync('python3',[generator,'verify',path.join(tmp,'fixture.'+k.toLowerCase()),file,String(n)],{encoding:'utf8'}).trim())
  }
  await page.goto(origin);await btn('选择文件').waitFor();await select('PDF')
  if(baseline){
    assert.equal(await tool.locator('option[value=text-review]').count(),0)
    const titles=await tool.locator('option').allTextContents()
    assert.ok(titles.some(v=>v.includes('可搜索 PDF'))&&titles.some(v=>v.includes('管理 PDF 页面')))
    assert.equal(await btn('查看已有文字').count(),0)
    console.log('BASELINE: ordinary PDF selected, existing page editor/OCR tools exposed but no existing-text reading or UTF-8 TXT tool.')
  }else{
    await btn('查找工具').click()
    await page.getByLabel('按名称或用途').fill('文字核对')
    await page.locator('dialog button[data-tool=text-review]').click()
    assert.equal(await tool.inputValue(),'text-review');await btn('查看已有文字').click()
    await waitPage(1);await body.waitFor()
    const text=await body.inputValue();for(const word of ['中文档案','日本語','English 123'])assert.ok(text.replace(/\s+/g,'').includes(word.replace(/\s+/g,'')),text)
    await page.getByText(/可能包含透明、隐藏或被遮盖的文字/).waitFor()
    await btn('复制本页文字').click();await page.getByText(/已复制当前页文字/).waitFor()
    assert.equal(await page.evaluate(()=>window.reviewFixtureState.clipboard[0]),text)
    await neutral();assert.deepEqual(await outputs(),[])
    console.log('PASS find tool by task intent, actual PDF page read and explicit copy; warning, CJK and English, no OCR/index/queue/output writes')
    await btn('下一文字页').click();await page.getByText('结构空白',{exact:true}).waitFor();await waitPage(2);assert.ok(await btn('复制本页文字').isDisabled())
    await btn('下一文字页').click();await page.getByText('没有可提取文字',{exact:true}).waitFor();await waitPage(3);assert.ok(await btn('复制本页文字').isDisabled())
    await page.getByLabel('跳到第几页').fill('9');await btn('前往').click();await page.getByText(/请输入 1 至 4/).waitFor()
    await page.getByLabel('跳到第几页').fill('4');await btn('前往').click();await waitPage(4);await body.waitFor()
    assert.match(await body.inputValue(),/INVISIBLE TEST/);assert.match(await body.inputValue(),/COVERED TEST/)
    console.log('PASS real physical pages, blank versus image-only, invalid jump and hidden/covered text visible with warning')
    await page.evaluate(()=>window.reviewFixtureState.cancelFolder=true);await single();await btn('另存 UTF-8 TXT').click();await page.getByText(/已取消，本次未生成 TXT/).waitFor();assert.deepEqual(await outputs(),[])
    await page.evaluate(()=>{const s=window.reviewFixtureState;s.cancelFolder=false;s.hold=true})
    await all();await btn('另存 UTF-8 TXT').click();await page.evaluate(()=>window.reviewFixtureState.events['text-review-step']({Token:'unrelated-token',Done:99,Total:99}));assert.equal(await page.getByText('读取第 99 / 99 个待导出页…',{exact:true}).count(),0);await btn('取消导出').click();await page.getByText(/已取消，本次未生成 TXT/).waitFor();assert.deepEqual(await outputs(),[])
    assert.equal(await page.evaluate(()=>window.reviewFixtureState.cancelTokens.length),1)
    await page.evaluate(()=>window.reviewFixtureState.hold=false)
    console.log('PASS native-folder cancellation and scoped UI cancellation publish no synthetic products; Go mid-export cancellation tested independently')
    await single();let old=await outputs();await btn('另存 UTF-8 TXT').click();await page.getByText(/已另存 UTF-8 TXT：1 页/).waitFor();await verifyDir('PDF',4,old)
    await all();old=await outputs();await btn('另存 UTF-8 TXT').click();await page.getByText(/已另存 UTF-8 TXT：4 页/).waitFor();await verifyDir('PDF',0,old)
    await btn('关闭文字层查看').click();assert.equal(await d.count(),0)
    assert.equal(await btn('查看已有文字').evaluate(e=>e===document.activeElement),true)
    await select('OFD');await open();assert.match(await body.inputValue(),/中文档案/);await neutral()
    const selected=await page.getByLabel('当前批次',{exact:true}).inputValue()
    await page.evaluate(()=>{const s=window.reviewFixtureState,id=s.add('PDF');s.events['scan-added'](id)})
    await page.getByLabel('当前批次',{exact:true}).locator('option').nth(2).waitFor({state:'attached'})
    assert.equal(await page.getByLabel('当前批次',{exact:true}).inputValue(),selected)
    await page.keyboard.press('Control+k');await page.keyboard.press('Control+o')
    assert.equal(await page.getByRole('dialog').count(),1);assert.equal(await page.evaluate(()=>window.reviewFixtureState.picks),2)
    await page.getByLabel('跳到第几页').fill('4');await btn('前往').click();await waitPage(4);await body.waitFor();assert.match(await body.inputValue(),/INVISIBLE OFD/)
    await all();old=await outputs();await btn('另存 UTF-8 TXT').click();await page.getByText(/已另存 UTF-8 TXT：4 页/).waitFor();await verifyDir('OFD',0,old)
    for(const [width,height] of [[320,640],[390,640],[1160,820]]){
      await page.setViewportSize({width,height})
      const geo=await d.evaluate(el=>({sw:el.scrollWidth,cw:el.clientWidth,left:el.getBoundingClientRect().left,right:el.getBoundingClientRect().right,footer:el.querySelector('footer').getBoundingClientRect().bottom}))
      assert.ok(geo.sw<=geo.cw+1&&geo.left>=0&&geo.right<=width+1&&geo.footer<=height+1,JSON.stringify({width,...geo}))
      for(const b of [btn('复制本页文字'),btn('另存 UTF-8 TXT'),btn('关闭文字层查看')]){
        const rect=await b.boundingBox()
        assert.ok(rect&&rect.x>=0&&rect.y>=0&&rect.x+rect.width<=width+1&&rect.y+rect.height<=height+1,JSON.stringify({width,rect}))
      }
      if(width<500){
        await btn('复制本页文字').click();await page.getByText(/已复制当前页文字/).waitFor()
        const before=await outputs();await page.evaluate(()=>window.reviewFixtureState.cancelFolder=true)
        await btn('另存 UTF-8 TXT').click();await page.getByText(/已取消，本次未生成 TXT/).waitFor();assert.deepEqual(await outputs(),before)
        await page.evaluate(()=>window.reviewFixtureState.cancelFolder=false)
        await btn('关闭文字层查看').click();await d.waitFor({state:'detached'})
        assert.equal(await btn('查看已有文字').evaluate(e=>e===document.activeElement),true)
        await open()
      }
      console.log('PASS readable dialog with actual copy/save-cancel/close controls reachable',width,height,JSON.stringify(geo))
    }
    await btn('关闭文字层查看').click()
    assert.equal(await page.getByLabel('当前批次',{exact:true}).inputValue(),selected)
    // Stale original after a successful read must block native copy/export.
    await open()
    const changed=Buffer.from(original.OFD);changed[8]^=1;await fs.writeFile(path.join(tmp,'fixture.ofd'),changed)
    old=await outputs();await btn('复制本页文字').click();await page.getByRole('alert').filter({hasText:'源文件已变化'}).waitFor()
    await btn('另存 UTF-8 TXT').click();await page.getByRole('alert').filter({hasText:'源文件已变化'}).waitFor();assert.deepEqual(await outputs(),old)
    await fs.writeFile(path.join(tmp,'fixture.ofd'),original.OFD)
    await btn('关闭文字层查看').click()
    execFileSync('python3',['-c',[
      'import io,zipfile,sys,pathlib',
      'p=pathlib.Path(sys.argv[1]);b=io.BytesIO()',
      'with zipfile.ZipFile(p) as src, zipfile.ZipFile(b,"w",compression=zipfile.ZIP_DEFLATED) as dst:',
      ' for n in src.namelist(): dst.writestr(n,b"<Page><Content><Layer><TextObject/></Layer></Content></Page>" if n.endswith("/P2/Content.xml") else src.read(n))',
      'p.write_bytes(b.getvalue())'
    ].join('\n'),path.join(tmp,'fixture.ofd')])
    await open();await btn('下一文字页').click();await page.getByText('此页无法完整提取',{exact:true}).waitFor()
    assert.ok(await btn('复制本页文字').isDisabled());assert.ok(await btn('另存 UTF-8 TXT').isDisabled())
    old=await outputs();await all();await btn('另存 UTF-8 TXT').click();await page.getByRole('alert').filter({hasText:'第 2 页无法完整提取'}).waitFor()
    assert.deepEqual(await outputs(),old)
    await btn('关闭文字层查看').click();await fs.writeFile(path.join(tmp,'fixture.ofd'),original.OFD)
    console.log('PASS damaged OFD page remains unreadable, copy/current export blocked, complete export rejects without partial TXT')
    assert.equal(sha(await fs.readFile(path.join(tmp,'fixture.pdf'))),actualHashes.PDF);assert.equal(sha(await fs.readFile(path.join(tmp,'fixture.ofd'))),actualHashes.OFD)
    assert.equal((await fs.readdir(tmp)).filter(n=>/fulltext|index/i.test(n)).length,0);await neutral();console.log('PASS OFD exact text, modal/shortcut/scan isolation, stale source rejects copy and export, source SHA unchanged')
  }
  assert.deepEqual(denied,[]);assert.deepEqual(errors,[]);console.log('Zero external requests and page errors')
 }finally{if(browser)await browser.close();await new Promise(ok=>server.listening?server.close(ok):ok());await fs.rm(tmp,{recursive:true,force:true})}
}
main().catch(e=>{console.error(e);process.exitCode=1})
