// Cross-platform synthetic acceptance for the built Desktop.vue and the actual
// scanner/Queue.Preview/Queue.Export. The Wails picker and OS file dialog are
// replaced by test callbacks; this is not a Windows native-dialog smoke test.
// In desktop/: go build -o /tmp/page-bridge ./testdata/page-move
// Set DOCTRANS_PAGE_BRIDGE, DOCTRANS_PLAYWRIGHT_MODULE and DOCTRANS_CHROMIUM.
// Optional signed synthetic fixture: DOCTRANS_SIGNED_FIXTURE. No user files.
// Pass --baseline to observe the legacy absence and loss of selection on undo.
const assert=require('node:assert/strict'), fs=require('node:fs/promises')
const path=require('node:path'), os=require('node:os'), http=require('node:http')
const {execFileSync,spawnSync}=require('node:child_process'),{createHash}=require('node:crypto')
const {chromium}=require(process.env.DOCTRANS_PLAYWRIGHT_MODULE||'playwright')
const dist=path.resolve(process.env.DOCTRANS_TEST_DIST || path.join(__dirname,'../dist'))
const bridge=process.env.DOCTRANS_PAGE_BRIDGE
const sha=b=>createHash('sha256').update(b).digest('hex')
const baseline=process.argv.includes('--baseline')
const makePDF=(count)=>{
  const parts=['<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Count '+count+' /Kids ['+Array.from({length:count},(_,i)=>(4+2*i)+' 0 R').join(' ')+'] >>',
    '<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>']
  for(let i=0;i<count;i++){
    const b='0.2 0.45 0.7 rg '+(10+3*i)+' 30 18 24 re f\n0 g BT /F1 13 Tf 14 90 Td (ARCHIVE-'+String(i+1).padStart(3,'0')+') Tj ET\n'
    parts.push('<< /Type /Page /Parent 2 0 R /MediaBox [0 0 180 120] /Resources << /Font << /F1 3 0 R >> >> /Contents '+(5+2*i)+' 0 R >>')
    parts.push('<< /Length '+b.length+' >>\nstream\n'+b+'endstream')
  }
  let str='%PDF-1.4\n', offsets=[]
  parts.forEach((s,i)=>{offsets.push(str.length);str+=(i+1)+' 0 obj\n'+s+'\nendobj\n'})
  const xref=str.length
  str+='xref\n0 '+(parts.length+1)+'\n0000000000 65535 f \n'+offsets.map(x=>String(x).padStart(10,'0')+' 00000 n \n').join('')+
    'trailer\n<< /Size '+(parts.length+1)+' /Root 1 0 R >>\nstartxref\n'+xref+'\n%%EOF\n'
  return Buffer.from(str,'ascii')
}
async function main(){
  if(!bridge)throw Error('Set DOCTRANS_PAGE_BRIDGE to the local fixture adapter')
  await fs.access(path.join(dist,'index.html'))
  const tmp=await fs.mkdtemp(path.join(process.env.DOCTRANS_EVIDENCE_ROOT || os.tmpdir(),'doc-pages-'))
  const input=path.join(tmp,'synthetic-36.pdf'), out=path.join(tmp,'exports')
  await fs.writeFile(input,makePDF(36));await fs.mkdir(out)
  const inputs={1:input}
  if(process.env.DOCTRANS_SIGNED_FIXTURE){inputs[2]=path.join(tmp,'signed-synthetic.pdf');await fs.copyFile(process.env.DOCTRANS_SIGNED_FIXTURE,inputs[2])}
  const originals=Object.fromEntries(await Promise.all(Object.entries(inputs).map(async([id,p])=>[id,sha(await fs.readFile(p))])))
  const call=(id,req)=>{
    if(!Object.hasOwn(inputs,id))throw Error('unknown synthetic job')
    const r=spawnSync(bridge,[inputs[id],out],{input:JSON.stringify(req),encoding:'utf8',maxBuffer:8e6})
    if(r.status!==0)throw Error('Fixture adapter failed: '+String(r.error||r.stderr))
    const v=JSON.parse(r.stdout)
    if(v.Error)throw Error(v.Error)
    return v
  }
  const serv=http.createServer(async(req,res)=>{
    try{
      if(req.method!=='GET')throw Error()
      const url=new URL(req.url,'http://127.0.0.1/'),m=url.pathname.match(/^\/preview\/(\d+)$/)
      if(m){const v=call(+m[1],{Operation:'preview'});res.writeHead(200,{'Content-Type':'application/octet-stream','X-Document':v.Version,'Cache-Control':'no-store'});res.end(Buffer.from(v.Data,'base64'));return}
      const f=path.resolve(dist,'.'+(url.pathname==='/'?'/index.html':decodeURIComponent(url.pathname)))
      if(!f.startsWith(dist+path.sep))throw Error()
      const bytes=await fs.readFile(f)
      res.setHeader('Content-Type',({'.html':'text/html; charset=utf-8','.css':'text/css','.js':'application/javascript','.mjs':'application/javascript'})[path.extname(f)]||'application/octet-stream')
      res.end(bytes)
    }catch{res.writeHead(404);res.end()}
  })
  await new Promise((ok,fail)=>serv.once('error',fail).listen(0,'127.0.0.1',ok))
  const origin='http://127.0.0.1:'+serv.address().port, results=[],calls=[],errors=[],blocked=[]
  let browser, cancelNext=false, wrongNext=false
  try{
    browser=await chromium.launch({headless:true, ...(process.env.DOCTRANS_CHROMIUM?{executablePath:process.env.DOCTRANS_CHROMIUM}:{})})
    const context=await browser.newContext({viewport:{width:900,height:660}})
    await context.route('**/*',r=>{if(r.request().method()==='GET'&&r.request().url().startsWith(origin+'/'))return r.continue();blocked.push(r.request().url());return r.abort()})
    await context.exposeFunction('syntheticExport',(id,version,edits)=>{
      calls.push({id,version,edits})
      if(cancelNext){cancelNext=false;return {Dir:'',Pages:0,Bytes:0}}
      const v=call(id,{Operation:'export',Version:wrongNext?'stale-preview-version':version,Edits:edits}).Result
      results.push({id,edits,dir:v.Dir});return v
    })
    await context.addInitScript(()=>{
      let id=0
      window.go={main:{App:{
        Settings:async()=>({Mode:'quick',Dark:false}),Save:async()=>{},
        Pick:async()=>++id,Tasks:async()=>!id?[]:[{ID:id,Status:'done',Count:1,Name:'合成文档',Bytes:6000,ByKind:{PDF:1}}],
        Page:async()=>[{Path:'T:\\合成测试\\'+id+'.pdf',Kind:'PDF',Size:6000,Detail:''}],
        ExportPages:(id,v,e)=>window.syntheticExport(id,v,e)
      }}}
    })
    const p=await context.newPage();p.setDefaultTimeout(10000);p.on('pageerror',e=>errors.push(String(e)))
    const btn=(name)=>p.getByRole('button',{name,exact:true}), label=n=>p.getByLabel(n,{exact:true})
    const dialog=p.getByRole('dialog',{name:'页面管理'}), group=p.getByRole('group',{name:'移动选中页',exact:true})
    const range=label('原页码'),anchor=label('目标原页码'), move=btn('移动选中页'),confirm=btn('确认移动')
    const log=s=>console.log('PASS',s)
    const enter=async(locator)=>{await locator.focus();await p.keyboard.press('Enter')}
    const selected=async(s)=>{await range.fill(s);await range.press('Enter')}
    const start=async()=>{await btn('选择文件').click();await btn('打开页面编辑器').click();await dialog.waitFor();await dialog.locator('article canvas').first().waitFor()}
    await p.goto(origin);await start()
    await p.waitForFunction(()=>document.querySelector('article canvas')?.width>100)
    assert.equal(await dialog.locator('article').count(),12);log('actual PDF.js thumbnail grid: 12 visible of 36 source pages')
    if(baseline){
      assert.equal(await move.count(),0)
      await selected('2,13,25');await btn('旋转').click();await btn('下一组').click();await btn('下一组').click()
      await btn('撤销').click();assert.match(await dialog.innerText(),/已选 0 页/);assert.match(await dialog.innerText(),/3 \/ 3/)
      log('baseline reproduced: no group move; undo loses selection and remains on a different thumbnail group')
    }else{
      assert.equal(await move.isDisabled(),true)
      await selected('13');await btn('旋转').click()
      await btn('下一组').click();await selected('25,2,13')
      await enter(move)
      assert.equal(await label('目标位置').evaluate(e=>document.activeElement===e),true)
      await anchor.fill('13');assert.equal(await confirm.isDisabled(),true)
      await group.getByText('目标页不能是已选页。').waitFor()
      await anchor.fill('120');assert.equal(await confirm.isDisabled(),true)
      await anchor.press('Escape');await group.waitFor({state:'hidden'})
      assert.equal(await move.evaluate(e=>document.activeElement===e),true)
      assert.ok(await dialog.isVisible());assert.equal(calls.length,0)
      log('keyboard panel/focus restoration; invalid or selected anchor + Escape: no edit or write')
      async function moveAfter32(){
        await enter(move);await anchor.fill('32')
        await group.getByText('将按当前相对顺序移至第 30 至 32 位。').waitFor()
        await anchor.press('Enter')
        await group.waitFor({state:'hidden'})
        assert.equal(await move.evaluate(e=>document.activeElement===e),true)
        assert.match(await dialog.innerText(),/3 \/ 3/)
        for(const n of [2,13,25])assert.equal(await label('原第 '+n+' 页').isChecked(),true)
        assert.match(await dialog.locator('article').filter({has:label('原第 13 页')}).innerText(),/原 13.*90°/)
      }
      await moveAfter32();await btn('撤销').click()
      assert.match(await dialog.innerText(),/已选 3 页/);assert.match(await dialog.innerText(),/2 \/ 3/)
      assert.equal(await label('原第 13 页').isChecked(),true)
      assert.match(await dialog.locator('article').filter({has:label('原第 13 页')}).innerText(),/原 13.*90°/)
      log('undo restores selection, earlier rotation, order and original thumbnail group')
      await moveAfter32()
      for(const width of [390,780,1366]){
        await p.setViewportSize({width,height:660})
        await enter(move);await label('目标位置').selectOption('last')
        assert.ok(await group.evaluate(el=>el.scrollWidth<=el.clientWidth+1))
        await btn('取消移动').click()
      }
      log('390/780/1366-pixel move panel has no horizontal overflow')
      await enter(btn('另存全部 36 页'))
      await dialog.getByText(/已保存 36 页/).waitFor()
      assert.equal(calls.length,1);assert.equal(calls[0].version,originals[1])
      const expected=Array.from({length:36},(_,i)=>i+1).filter(x=>![2,13,25].includes(x));expected.splice(expected.indexOf(32)+1,0,2,13,25)
      const readText=f=>execFileSync('pdftotext',['-layout',f,'-'],{encoding:'utf8'}).split('\f').map(x=>x.match(/ARCHIVE-(\d+)/)?.[1]).filter(Boolean).map(Number)
      const full=path.join(results[0].dir,'pages.pdf')
      assert.deepEqual(readText(full),expected)
      assert.deepEqual(calls[0].edits.map(x=>x.Page),expected)
      assert.deepEqual(calls[0].edits.filter(x=>x.Turn),[{Page:13,Turn:90}])
      log('real Go PDF full export independently read by Poppler: all 36 labels in correct order, once each')
      await enter(btn('提取选中页'));await dialog.getByText(/已保存 3 页/).waitFor()
      assert.deepEqual(readText(path.join(results[1].dir,'pages.pdf')),[2,13,25])
      assert.notEqual(results[0].dir,results[1].dir)
      const previous=sha(await fs.readFile(full)),files=await fs.readdir(out)
      cancelNext=true;await enter(btn('提取选中页'));await dialog.getByText('已取消保存').waitFor()
      wrongNext=true;await enter(btn('提取选中页'));await dialog.getByText(/内容已变动/).waitFor();wrongNext=false
      assert.deepEqual(await fs.readdir(out),files)
      assert.equal(sha(await fs.readFile(full)),previous)
      assert.deepEqual(readText(full),expected)
      log('selected-group extraction; separate outputs; cancel and stale-version guard preserve originals/results')
      if(inputs[2]){
        await btn('关闭页面管理').click();await start();const old=await fs.readdir(out)
        await dialog.getByRole('button',{name:/另存全部/}).click()
        await dialog.getByText(/为避免破坏签名/).waitFor();assert.deepEqual(await fs.readdir(out),old)
        assert.equal(sha(await fs.readFile(inputs[2])),originals[2]);log('real signed synthetic PDF is refused; source bytes unchanged and no output')
      }
    }
    assert.deepEqual(errors,[]);assert.deepEqual(blocked,[])
    for(const [k,f] of Object.entries(inputs))assert.equal(sha(await fs.readFile(f)),originals[k])
    await fs.writeFile(path.join(tmp,'evidence.json'),JSON.stringify({baseline,originals,results,calls,errors,blocked},null,2))
    console.log('evidence',tmp);log('all source bytes unchanged; no external requests or unhandled page errors')
  }finally{if(browser)await browser.close();await new Promise(ok=>serv.close(ok))}
}
main().catch(e=>{console.error(e);process.exitCode=1})
