// Real Chromium production UI. Source scan, native component status and submit
// are deterministic Wails fixtures; no real files or external services.
const assert=require('node:assert/strict'),fs=require('node:fs/promises'),path=require('node:path'),http=require('node:http')
const {chromium}=require(process.env.DOCTRANS_PLAYWRIGHT_MODULE||'playwright')
const root=path.resolve(process.argv[2]||'frontend/dist'),baseline=process.argv.includes('--baseline')
async function main(){
 const server=http.createServer(async(req,res)=>{
  try{if(req.method!=='GET')throw Error();const u=decodeURIComponent(new URL(req.url,'http://localhost').pathname),p=path.resolve(root,'.'+(u==='/'?'/index.html':u))
   if(!p.startsWith(root+path.sep))throw Error()
   res.setHeader('Content-Type',({'.html':'text/html; charset=utf-8','.js':'application/javascript','.mjs':'application/javascript','.css':'text/css'})[path.extname(p)]||'application/octet-stream');res.end(await fs.readFile(p))
  }catch{res.writeHead(404);res.end()}
 })
 let browser
 try{
  await new Promise((ok,fail)=>server.once('error',fail).listen(0,'127.0.0.1',ok));const origin='http://127.0.0.1:'+server.address().port
  browser=await chromium.launch({headless:true,executablePath:process.env.DOCTRANS_CHROMIUM||undefined,args:['--no-sandbox','--disable-dev-shm-usage']})
  const ctx=await browser.newContext({viewport:{width:1160,height:800},serviceWorkers:'block'}),denied=[],errors=[]
  await ctx.route('**/*',r=>{const q=r.request();if(q.url().startsWith(origin+'/')&&q.method()==='GET')return r.continue();denied.push(q.url());return r.abort()})
  await ctx.addInitScript(()=>{
   const S=window.finderFixture={files:{},ids:[],next:[],receipts:[],submits:[],modeSaved:[],events:{},pickCalls:0,components:0}
   const row=name=>({Path:'R:\\合成\\'+name,Kind:/\.pdf$/i.test(name)?'PDF':/\.docx?$/i.test(name)?'Office':'图片',Size:1200,Detail:'合成'})
   S.add=names=>{const id=S.ids.length+1;S.ids.push(id);S.files[id]=names.map(row);return id}
   window.go={main:{App:{
    Settings:async()=>({Mode:'quick',Dark:false}),Save:async p=>S.modeSaved.push(p.Mode),
    Pick:async()=>{S.pickCalls++;return S.add(S.next)},
    Tasks:async()=>S.ids.map(ID=>{const r=S.files[ID],ByKind={};for(const p of r)ByKind[p.Kind]=(ByKind[p.Kind]||0)+1;return {ID,Name:'夹具 '+ID,Count:r.length,ByKind,Status:'done',Bytes:r.length*1200,Errors:0,Skipped:0}}),
    Page:async(id,offset)=>S.files[id].slice(offset,offset+100),
    OcrStatus:async()=>{S.components++;return {Ready:true,Message:'OCR 已就绪'}},OfficeStatus:async()=>({Ready:true,Message:'Office 已就绪'}),
    CreateBatchTask:async(id,spec)=>{S.submits.push({id,spec});const receipt={ID:'task-'+S.submits.length,Name:'真实调用夹具',Status:'queued',CreatedAt:'',OutputDir:'R:\\结果',Source:'manual',Items:[],Done:0,Failed:0,Running:0,Pending:1,Spec:spec};S.receipts.push(receipt);return receipt},
    BatchTasks:async()=>S.receipts,WatchRules:async()=>[],WatchHistory:async()=>[],FulltextStats:async()=>({Docs:0,Pages:0,Chars:0}),
    ConversionPresets:async()=>({items:[],state:'ready',revision:'empty'}),
    RunQc:async()=>({Dir:'',Message:'',Total:0})
   }}}
   window.runtime={EventsOn:(n,cb)=>{S.events[n]=cb;return()=>delete S.events[n]},OnFileDrop(){},OnFileDropOff(){}}
  })
  const page=await ctx.newPage();page.setDefaultTimeout(7000);page.on('pageerror',e=>errors.push(String(e)))
  const btn=n=>page.getByRole('button',{name:n,exact:true}),tool=()=>page.getByLabel('处理方式')
  const open=async()=>{await btn('查找工具').click();await page.getByRole('dialog',{name:'查找工具'}).waitFor();assert.equal(await page.getByLabel('按名称或用途').evaluate(e=>e===document.activeElement),true)}
  const search=async s=>{await page.getByLabel('按名称或用途').fill(s);await page.waitForFunction(()=>document.querySelector('dialog[open] [role=status]')!==null)}
  const rows=()=>page.locator('dialog[open] button[data-tool]'),find=id=>page.locator('dialog[open] button[data-tool="'+id+'"]')
  const close=async()=>{await page.keyboard.press('Escape');await page.getByRole('dialog',{name:'查找工具'}).waitFor({state:'detached'})}
  const pick=async(names)=>{const id=await page.evaluate(names=>{window.finderFixture.next=names;return window.finderFixture.ids.length+1},names);await btn('选择文件').click();await page.getByText(names[0],{exact:true}).first().waitFor()}
  const none=async()=>assert.equal(await page.evaluate(()=>window.finderFixture.submits.length),0)
  await page.goto(origin);await btn('选择文件').waitFor()
  if(baseline){
    await pick(['扫描件.pdf','合同.docx'])
    const options=await tool().locator('option').allTextContents()
    assert.ok(options.some(t=>t.includes('可搜索 PDF')));assert.ok(options.some(t=>t.includes('PDF 页码')))
    for(const phrase of ['识别文字','双层PDF','页脚编号'])assert.equal(options.filter(v=>v.includes(phrase)).length,0)
    assert.equal(await btn('查找工具').count(),0)
    await tool().selectOption('page-numbers')
    await page.getByText('此工具只接受 PDF，请按类型分批。',{exact:true}).waitFor()
    assert.ok(await btn('设置页码').isDisabled());await none()
    console.log('BASELINE: 13 title-only entries; three natural task phrases have no matches. Choosing a tool for mixed input shows incompatibility only after changing the selected tool.')
  }else{
    await open();await search('页脚编号');await find('page-numbers').waitFor()
    assert.equal(await rows().count(),1)
    assert.match(await find('page-numbers').innerText(),/尚未选择文件/)
    await page.keyboard.press('Enter');assert.equal(await tool().inputValue(),'page-numbers')
    assert.ok(await btn('设置页码').isDisabled());await none()
    assert.equal(await btn('查找工具').evaluate(e=>e===document.activeElement),true)
    await tool().selectOption('')
    console.log('PASS no-source discovery with Chinese intent, only selection, focus returned, no submission')
    await pick(['扫描件.pdf','合同.docx'])
    await open();await search('双层ＰＤＦ');await find('ocr').waitFor()
    assert.match(await find('ocr').innerText(),/当前批次不匹配/)
    await page.getByLabel('隐藏当前批次不匹配的工具').check()
    await page.getByText('有搜索结果，但不适用于当前批次。',{exact:true}).waitFor();assert.equal(await rows().count(),0)
    await btn('显示不匹配工具').click();await find('ocr').click()
    assert.equal(await tool().inputValue(),'ocr');assert.ok(await btn('识别为 PDF').isDisabled());await none()
    await open();await search('无此功能ABC');await page.getByText('未找到相关工具。',{exact:true}).waitFor()
    await btn('清空搜索').click();assert.equal(await rows().count(),await tool().locator('option').count()-1)
    await search('页脚编号');await close();assert.equal(await tool().inputValue(),'ocr');await none()
    console.log('PASS mixed-source explanation/filter, show incompatible intentionally, empty search and escape leave selection intact')
    await pick(['甲.pdf','乙.pdf']);await tool().selectOption('')
    assert.equal(await btn('合并 PDF').isEnabled(),true)
    await btn('选择文件').focus();await page.keyboard.press('Control+k');await page.getByRole('dialog',{name:'查找工具'}).waitFor()
    assert.match(await find('merge').innerText(),/当前工具|模式推荐/)
    assert.match(await find('page-numbers').innerText(),/一份 PDF/)
    await search('合并文档');await page.keyboard.press('ArrowDown')
    assert.equal(await find('merge').evaluate(e=>e===document.activeElement),true)
    await page.keyboard.press('Enter');assert.equal(await tool().inputValue(),'merge');await none()
    assert.equal(await btn('选择文件').evaluate(e=>e===document.activeElement),true)
    console.log('PASS Ctrl+K, down/enter and original focused control restored; recommends merge on two PDF without running')
    await pick(['第一张.png','第二张.tiff']);await tool().selectOption('')
    await page.getByText(/不能直接合成 PDF/).waitFor();await open();await search('图片合成');assert.match(await find('images').innerText(),/非 JPG\/PNG/)
    await search('图片格式转换');await find('process').click();assert.equal(await tool().inputValue(),'process');assert.ok(await btn('处理图片').isEnabled());await none()
    await open();await search('OCR')
    const input=page.getByLabel('按名称或用途')
    await input.evaluate(el=>{el.dispatchEvent(new CompositionEvent('compositionstart',{bubbles:true}));el.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',isComposing:true,keyCode:229,bubbles:true,cancelable:true}))})
    assert.ok(await page.getByRole('dialog',{name:'查找工具'}).isVisible());assert.equal(await tool().inputValue(),'process')
    await input.evaluate(el=>el.dispatchEvent(new CompositionEvent('compositionend',{bubbles:true})))
    await search('识别文字');await find('ocr').waitFor();await page.keyboard.press('Enter')
    if(await page.getByRole('dialog',{name:'查找工具'}).count()){assert.equal(await find('ocr').evaluate(e=>e===document.activeElement),true);assert.equal(await tool().inputValue(),'process');await page.keyboard.press('Enter')}
    assert.equal(await tool().inputValue(),'ocr');await none()
    console.log('PASS TIFF incompatibility is explicit, alternate tool discovery, Chinese IME Enter does not choose prematurely')
    // Asynchronous scan result while finder is up must not redirect the batch
    // or convert it; it only updates the available source list.
    const previous=await page.getByLabel('当前批次',{exact:true}).inputValue()
    await open();await page.evaluate(()=>{const s=window.finderFixture,id=s.add(['后来文件.pdf']);s.events['scan-added'](id)})
    await page.getByLabel('当前批次',{exact:true}).locator('option').nth(3).waitFor({state:'attached'})
    assert.equal(await page.getByLabel('当前批次',{exact:true}).inputValue(),previous);await close()
    console.log('PASS a background scan updates batches without silently changing source selection')
    for(const [width,height] of [[320,640],[390,650],[780,740],[1160,800]]){
      await page.setViewportSize({width,height})
      await open();await search('PDF')
      assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),width+' body overflow')
      const d=page.getByRole('dialog',{name:'查找工具'})
      const geo=await d.evaluate(el=>({sw:el.scrollWidth,cw:el.clientWidth,left:el.getBoundingClientRect().left,right:el.getBoundingClientRect().right,list:el.querySelector('ul').clientHeight,footer:el.querySelector('footer').getBoundingClientRect().bottom}))
      assert.ok(geo.sw<=geo.cw+1&&geo.left>=0&&geo.right<=width+1&&geo.list>20&&geo.footer<=height+1,JSON.stringify({width,...geo}))
      await page.keyboard.press('ArrowDown');assert.ok(await rows().first().evaluate(e=>e===document.activeElement))
      await close()
      console.log('PASS responsive tool finder',width,height,JSON.stringify(geo))
    }
    // Verify choosing from the tool finder follows the unchanged existing
    // recommendation + queue path, and Ctrl+K is confined to document conversion.
    const chooseMode=async name=>page.locator('label.mode').filter({hasText:name}).click()
    await chooseMode('高清转换');assert.equal(await tool().inputValue(),'');assert.ok(await btn('识别为 PDF').isEnabled())
    await chooseMode('档案专业');assert.ok(await btn('生成质检报告').isEnabled())
    await chooseMode('快速转换');assert.ok(await btn('合成 PDF').isDisabled())
    await open();await search('图片格式转换');await find('process').click();await none()
    await btn('处理图片').click();await page.getByRole('navigation',{name:'工作区'}).getByRole('button',{name:'任务中心',exact:true}).waitFor()
    await page.waitForFunction(()=>window.finderFixture.submits.length===1)
    const submit=await page.evaluate(()=>window.finderFixture.submits[0]);assert.equal(String(submit.id),previous);assert.equal(submit.spec.Op,'process')
    await page.getByRole('navigation',{name:'工作区'}).getByRole('button',{name:'任务中心',exact:true}).focus()
    await page.keyboard.press('Control+k');assert.equal(await page.getByRole('dialog',{name:'查找工具'}).count(),0)
    await btn('文档转换').click();assert.equal(await tool().inputValue(),'process')
    console.log('PASS original three mode recommendations, exact current-batch queue submission only on explicit action, return retains tool')
  }
  assert.deepEqual(denied,[]);assert.deepEqual(errors,[]);console.log('Zero external requests and page errors')
 }finally{if(browser)await browser.close();await new Promise(ok=>server.listening?server.close(ok):ok())}
}
main().catch(e=>{console.error(e);process.exitCode=1})
