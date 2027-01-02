// Automated Wails frontend acceptance; no native I/O. Build frontend first.
// Usage: DOCTRANS_PLAYWRIGHT_MODULE=/path/to/playwright DOCTRANS_CHROMIUM=/path/to/chrome
// node frontend/tests/desktop-conversion.browser.cjs [path/to/dist] [--baseline]
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const http = require('node:http')
const path = require('node:path')
const { chromium } = require(process.env.DOCTRANS_PLAYWRIGHT_MODULE || 'playwright')
const root = path.resolve(process.argv[2] || path.join(__dirname,'../dist'))
const baseline = process.argv.includes('--baseline')
const rows = names => names.map(p=>({
  Path:p,Kind:/\.(docx|ods)$/i.test(p)?'Office':/\.pdf$/i.test(p)?'PDF':'图片',Size:1025,Detail:'合成样例'
}))
// Entirely synthetic, one-page PDF with a single drawn rectangle.
function fixturePDF(){
  const drawing='1 1 20 20 re f\n'
  const bodies=['<< /Type /Catalog /Pages 2 0 R >>','<< /Type /Pages /Kids [3 0 R] /Count 1 >>',
    '<< /Type /Page /Parent 2 0 R /MediaBox [0 0 72 72] /Resources << >> /Contents 4 0 R >>',
    '<< /Length '+drawing.length+' >>\nstream\n'+drawing+'endstream']
  let out='%PDF-1.4\n', offsets=[0]
  for(const [i,b] of bodies.entries()){offsets.push(out.length);out+=(i+1)+' 0 obj\n'+b+'\nendobj\n'}
  const xref=out.length
  out+='xref\n0 5\n0000000000 65535 f \n'+offsets.slice(1).map(o=>String(o).padStart(10,'0')+' 00000 n \n').join('')+'trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n'+xref+'\n%%EOF\n'
  return Buffer.from(out,'ascii')
}
async function main(){
  await fs.access(path.join(root,'index.html'))
  const serv = http.createServer(async(req,res)=>{
    try {
      if(req.method!=='GET')throw Error()
      const url=new URL(req.url,'http://127.0.0.1'), search=decodeURIComponent(url.pathname)
      if(/^\/preview\/\d+$/.test(search)){
        res.writeHead(200,{'Content-Type':'application/pdf','X-Document':'fixture-revision'})
        res.end(fixturePDF());return
      }
      const f=path.resolve(root,'.'+(search==='/'?'/index.html':search))
      if(!f.startsWith(root+path.sep))throw Error()
      res.setHeader('Content-Type',({'.html':'text/html; charset=utf-8','.js':'application/javascript','.css':'text/css','.mjs':'application/javascript'})[path.extname(f)] || 'application/octet-stream')
      res.end(await fs.readFile(f))
    }catch{res.writeHead(404);res.end()}
  })
  await new Promise((ok,fail)=>serv.once('error',fail).listen(0,'127.0.0.1',ok))
  const origin='http://127.0.0.1:'+serv.address().port
  let browser
  try { browser = await chromium.launch({headless:true, ...(process.env.DOCTRANS_CHROMIUM?{executablePath:process.env.DOCTRANS_CHROMIUM}:{})})
  } catch (e) { await new Promise(ok=>serv.close(ok)); throw e }
  const context=await browser.newContext({viewport:{width:780,height:560}})
  const forbidden=[]
  await context.route('**/*',route=>{
    if(route.request().url().startsWith(origin+'/') && route.request().method()==='GET')return route.continue()
    forbidden.push(route.request().url());return route.abort()
  })
  await context.addInitScript(()=>{
    const S = window.fixture={fileBatches:[], files:{}, ids:[], pickCalls:[], readPages:[], readIds:[], submits:[], reports:[], moves:[], receipts:[], events:{}, modeSaved:[], ocr:'ready', office:'ready', nextReceipt:'ok', nextQC:'cancel', held:false}
    const gate=()=>new Promise(ok=>{S.release=ok})
    const app={
      Settings:async()=>({Mode:sessionStorage.getItem('mode') || 'quick',Dark:false}),
      Save:async(s)=>{S.modeSaved.push(s.Mode);sessionStorage.setItem('mode',s.Mode)},
      Tasks:async()=>S.ids.map(id=>{
        const arr=S.files[id], ByKind={}
        for(const row of arr)ByKind[row.Kind]=(ByKind[row.Kind]||0)+1
        return {ID:id,Name:'样例批次 '+id,Status:'done',Count:arr.length,Bytes:arr.length*1025,Errors:0,Skipped:0,Hits:0,ByKind}
      }),
      Page:async(id,start)=>{S.readPages.push(start);S.readIds.push(id);return (S.files[id]||[]).slice(start,start+100)},
      Pick:async folder=>{
        S.pickCalls.push(folder)
        const batch=S.fileBatches.shift();if(!batch)return 0
        const id=1+S.ids.length;S.ids.push(id);S.files[id]=batch;return id
      },
      Move:async(id,index,delta)=>{S.moves.push([id,index,delta]);const a=S.files[id];a.splice(index+delta,0,...a.splice(index,1))},
      OcrStatus:async()=>{if(S.ocr==='throw')throw new Error('组件查询失败（合成）');return {Ready:S.ocr==='ready',Message:S.ocr==='ready'?'OCR 已就绪':'OCR 未就绪',ModelVersion:'fixture'}},
      OfficeStatus:async()=>{if(S.office==='throw')throw new Error('组件查询失败（合成）');return {Ready:S.office==='ready',Message:S.office==='ready'?'Office 已就绪':'Office 未就绪',Version:'fixture'}},
      CreateBatchTask:async(id,spec)=>{
        S.submits.push({id,spec})
        if(S.held)await gate()
        if(S.nextReceipt==='cancel')return {ID:''}
        const receipt={ID:'fixture-'+(S.receipts.length+1),Name:'合成任务',Status:'queued',OutputDir:'R:\\回归 只读夹具\\新结果',Source:'manual',CreatedAt:'',Spec:spec,Items:[],Done:0,Failed:0,Pending:0,Running:0}
        S.receipts.push(receipt);return receipt
      },
      RunQc:async(id,options)=>{S.reports.push({id,options});return S.nextQC==='cancel'?{Dir:'',Message:'',Files:[],Pass:0,Total:0}:{Dir:'R:\\夹具\\质检',Message:'合成质检报告',Files:[],Pass:1,Total:1}},
      BatchTasks:async()=>S.receipts, WatchRules:async()=>[], WatchHistory:async()=>[], FulltextStats:async()=>({Docs:0,Pages:0,Chars:0}),
      ArchiveTemplates:async()=>[{id:'fixture-tpl',name:'合成档案模板',builtin:true,fields:[]}],
      ExportCatalog:async()=>({Dir:'',Message:'',Pages:0,Bytes:0,Done:0,Failed:0}),
      CreateArchiveFolders:async()=>({Dir:'',Message:'',Pages:0,Bytes:0,Done:0,Failed:0}),
      ImportCatalog:async()=>S.importCancel?{Matched:0,Created:0,Issues:null,Message:''}:{Matched:2,Created:0,Issues:Array.from({length:121},(_,n)=>'第'+(n+2)+'行：编号冲突'),Message:'导入完成（合成回执）'},
      ApplyMetadata:async()=>({Applied:1,Skipped:null,Issues:null,Message:'已著录 1 个文件'}),
      ValidateArchive:async()=>null, DefaultArchiveRule:async()=>({Segments:[],SeqStart:1,Folder:'',SeqInPath:false}),
      ArchiveRecords:async()=>[], LicenseStatus:async()=>({State:'trial',Features:[],Message:'合成数据'}), UpdateConfig:async()=>({ManifestURL:''}), LegacyCandidates:async()=>[]
    }
    window.go={main:{App:app}}
    window.runtime={EventsOn:(n,cb)=>{S.events[n]=cb;return()=>delete S.events[n]}, OnFileDrop(){},OnFileDropOff(){}}
  })
  const page=await context.newPage()
  page.setDefaultTimeout(5000)
  const errors=[]
  page.on('pageerror',e=>errors.push(String(e)))
  const btn=(name)=>page.getByRole('button',{name,exact:true})
  const cases=[]
  const step=async(name,fn)=>{await fn();cases.push(name);console.log('PASS',name)}
  const fresh=async()=>{await page.goto(origin);await btn('选择文件').waitFor()}
  const pick=async(names,folder=false)=>{
    const before=await page.evaluate(()=>window.fixture.pickCalls.length)
    if(names)await page.evaluate(batch=>window.fixture.fileBatches.push(batch),rows(names))
    await btn(folder?'选择文件夹':'选择文件').click()
    await page.waitForFunction(n=>window.fixture.pickCalls.length===n+1,before)
    if(names)await page.waitForFunction(()=>window.fixture.readIds.at(-1)===window.fixture.ids.at(-1))
  }
  const choose=async(mode)=>{await page.getByRole('radio',{name:mode,exact:true}).check();await page.waitForFunction(()=>window.fixture.modeSaved.length>0)}
  try{
    await fresh()
    if(baseline){
      await step('baseline: 15 cards, no desktop modes, file picker below small viewport',async()=>{
        assert.equal(await page.locator('.covers button').count(),15)
        assert.equal(await page.getByRole('radio').count(),0)
        const rect=await btn('选择文件').boundingBox();assert.ok(rect.y+rect.height>560,JSON.stringify(rect))
        console.log('baseline picker y/bottom',rect.y,rect.y+rect.height)
      })
      await step('baseline: cancelling native QC dialog falsely reports all passed',async()=>{
        await pick(['Q:\\夹具\\源.png'])
        await page.locator('.covers button').filter({hasText:'转换前质检'}).click()
        await btn('开始转换前质检').click()
        await page.getByText('全部通过',{exact:true}).waitFor()
      })
      await step('baseline: aggregate 图片 category permits TIFF submission',async()=>{
        await pick(['Q:\\夹具\\含多页.tiff'])
        await page.locator('.covers button').filter({hasText:'图片转 PDF'}).click()
        await btn('开始图片转 PDF').click()
        assert.equal(await page.evaluate(()=>window.fixture.submits.at(-1)?.spec.ConvertOp),'images')
      })
      await step('baseline: archive silently drops issues after the 100th',async()=>{
        await page.locator('.covers button').filter({hasText:'档案著录'}).click()
        await btn('导入目录').click()
        await page.getByText('第2行：编号冲突',{exact:true}).waitFor()
        assert.equal(await page.locator('.archive .issues li').count(),100)
        assert.equal(await page.getByText('第122行：编号冲突',{exact:true}).count(),0)
      })
    }else{
      await step('default compact desktop view; keyboard mode navigation and persisted setting',async()=>{
        const defaultMode=page.getByRole('radio',{name:'快速转换',exact:true})
        assert.equal(await defaultMode.isChecked(),true)
        await defaultMode.focus();await page.keyboard.press('ArrowRight')
        await page.waitForFunction(()=>sessionStorage.getItem('mode')==='hd')
        await fresh()
        assert.equal(await page.getByRole('radio',{name:'高清转换'}).isChecked(),true)
        assert.equal(await page.evaluate(()=>window.fixture.submits.length),0)
      })
      await step('file/folder controls and submit button visible at native minimum and narrow zoom widths',async()=>{
        for(const [width,height] of [[780,560],[600,550],[390,700],[1160,800],[1440,900]]){
          await page.setViewportSize({width,height})
          const r=await btn('选择文件').boundingBox(), s=await btn('开始处理').boundingBox()
          assert.ok(r.y+r.height<=height,JSON.stringify({width,r}))
          assert.ok(s.y+s.height<=height,JSON.stringify({width,s}))
          assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));console.log('layout',width,height,'picker-bottom',r.y+r.height,'action-bottom',s.y+s.height)
        }
        await page.setViewportSize({width:780,height:560})
      })
      await step('cancelled file dialog does not change the source or submit',async()=>{
        await pick(null)
        assert.equal(await page.evaluate(()=>window.fixture.ids.length),0)
        assert.equal(await page.evaluate(()=>window.fixture.submits.length),0)
      })
      await step('Ctrl+O / Ctrl+Shift+O open the correct source dialog, not when typing or in other panels',async()=>{
        const before=await page.evaluate(()=>window.fixture.pickCalls.length)
        await btn('选择文件').focus();await page.keyboard.press('Control+o');await page.keyboard.press('Control+Shift+o')
        assert.deepEqual(await page.evaluate(n=>window.fixture.pickCalls.slice(n),before),[false,true])
        await page.getByLabel('处理方式').evaluate(el=>el.dispatchEvent(new KeyboardEvent('keydown',{key:'o',ctrlKey:true,bubbles:true,cancelable:true})))
        await btn('任务中心').click()
        await page.evaluate(()=>document.dispatchEvent(new KeyboardEvent('keydown',{key:'o',ctrlKey:true,bubbles:true,cancelable:true})))
        assert.equal(await page.evaluate(()=>window.fixture.pickCalls.length),before+2)
        await btn('文档转换').click()
      })
      await step('quick mode, Unicode paths, order, native folder selection and exact task receipt',async()=>{
        await choose('快速转换')
        const p1='X:\\非根目录\\办事材料 空格\\明细 甲.jpg',p2='\\\\fixture\\部门\\更长的名称-扫描乙.PNG'
        await pick([p1,p2],true)
        await page.getByText('明细 甲.jpg',{exact:true}).click()
        await page.getByText(p1,{exact:true}).waitFor()
        await btn('上移 更长的名称-扫描乙.PNG').focus();await page.keyboard.press('Enter')
        await page.waitForFunction(()=>window.fixture.moves.length===1)
        await page.waitForFunction(()=>document.querySelector('ol li .file-path summary')?.textContent.includes('扫描乙'))
        await page.waitForFunction(()=>document.activeElement.getAttribute('aria-label')==='下移 更长的名称-扫描乙.PNG')
        await btn('合成 PDF').click()
        await page.locator('nav [aria-current=page]').filter({hasText:'任务中心'}).waitFor()
        assert.equal(await page.evaluate(()=>window.fixture.submits[0].spec.Op),'convert')
        assert.equal(await page.evaluate(()=>window.fixture.submits[0].spec.ConvertOp),'images')
        assert.equal(await page.evaluate(()=>window.fixture.pickCalls.at(-1)),true)
        await page.getByText('保存位置：R:\\回归 只读夹具\\新结果',{exact:true}).waitFor()
        await btn('文档转换').click()
      })
      await step('unsupported image on page two blocks native write; active batch survives cancelled picker',async()=>{
        const many=Array.from({length:100},(_,i)=>'E:\\夹具\\'+i+'.png').concat('E:\\夹具\\第101项.tiff')
        await pick(many)
        await page.getByText('已扫描 · 101 个文件',{exact:false}).waitFor()
        const n=await page.evaluate(()=>window.fixture.submits.length)
        await btn('合成 PDF').click()
        await page.getByRole('status').filter({hasText:'第101项.tiff'}).waitFor()
        assert.equal(await page.evaluate(()=>window.fixture.submits.length),n)
        assert.ok(await page.evaluate(()=>window.fixture.readPages.includes(100)))
        await pick(null)
        assert.equal(await page.getByLabel('当前批次').inputValue(),'2')
      })
      await step('mixed sources have no automatic action, all 15 tools remain available',async()=>{
        await pick(['T:\\审批.pdf','T:\\台账.docx'])
        await page.getByText(/此批次不适合直接转换/).waitFor()
        assert.ok(await btn('开始处理').isDisabled())
        assert.equal(await page.getByLabel('处理方式').locator('option').count(),16)
      })
      await step('OCR status error blocks, retry recovers, only one submission across repeated click and output cancellation',async()=>{
        await page.evaluate(()=>window.fixture.ocr='throw')
        await pick(['M:\\test\\扫描.png'])
        await choose('高清转换')
        await btn('重新检查 OCR').waitFor()
        assert.ok(await btn('识别为 PDF').isDisabled())
        await page.evaluate(()=>{window.fixture.ocr='ready';window.fixture.nextReceipt='cancel';window.fixture.held=true})
        await btn('重新检查 OCR').click()
        await btn('识别为 PDF').click()
        await page.waitForFunction(()=>!!window.fixture.release)
        assert.ok(await btn('选择文件').isDisabled())
        const n=await page.evaluate(()=>window.fixture.submits.length)
        await page.locator('.submit-line .primary').evaluate(el=>el.click())
        await page.evaluate(()=>window.fixture.release())
        await btn('识别为 PDF').waitFor()
        assert.equal(await page.evaluate(()=>window.fixture.submits.length),n)
        assert.equal(await page.evaluate(()=>window.fixture.submits.at(-1).spec.Op),'ocr')
        assert.equal(await page.locator('.receipt').count(),0)
        await page.evaluate(()=>{window.fixture.nextReceipt='ok';window.fixture.held=false})
      })
      await step('archive QC cancel is not success; result reports only after a real receipt',async()=>{
        await choose('档案专业')
        await btn('生成质检报告').click()
        assert.equal(await page.getByText('全部通过',{exact:true}).count(),0)
        assert.equal(await page.locator('.receipt').count(),0)
        await page.evaluate(()=>window.fixture.nextQC='ok')
        await btn('生成质检报告').click()
        await page.getByText('全部通过',{exact:true}).waitFor()
      })
      await step('Office retains native-text PDF in HD and manual OFD parameters are honored',async()=>{
        await pick(['D:\\测试数据\\报表.docx'])
        await choose('高清转换')
        await btn('导出 PDF').waitFor()
        await page.getByLabel('处理方式').selectOption('office')
        await page.locator('details.options > summary').click()
        await page.locator('.image-opts select').selectOption('ofd-single')
        await btn('导出 OFD').click()
        await page.locator('nav [aria-current=page]').filter({hasText:'任务中心'}).waitFor()
        const s=await page.evaluate(()=>window.fixture.submits.at(-1).spec)
        assert.equal(s.Op,'office');assert.equal(s.Office.Output,'ofd-single')
      })
      await step('single PDF opens actual offline PDF.js editor; Escape closes without writing',async()=>{
        await btn('文档转换').click();await choose('快速转换')
        await pick(['Q:/多页目录/普通.pdf'])
        const n=await page.evaluate(()=>window.fixture.submits.length)
        await btn('打开页面编辑器').click()
        await page.getByRole('dialog',{name:'页面管理'}).getByText('共 1 页 · 已选 0 页').waitFor()
        await page.keyboard.press('Escape')
        await page.getByRole('dialog').waitFor({state:'detached'})
        assert.equal(await page.evaluate(()=>window.fixture.submits.length),n)
      })
      await step('archive and settings stay available without creating any jobs or contacting an update server',async()=>{
        const n=await page.evaluate(()=>window.fixture.submits.length)
        await btn('档案著录').click();await page.getByRole('heading',{name:'元数据模板',exact:true}).waitFor()
        await btn('授权与更新').click();await btn('清理缓存').waitFor()
        await btn('文档转换').click();await btn('选择文件').waitFor()
        assert.equal(await page.evaluate(()=>window.fixture.submits.length),n)
      })
      await step('all archive import issues including row 122 are inspectable, cancel preserves evidence, new clean results reset pagination',async()=>{
        await btn('档案著录').click()
        await btn('导出 CSV 目录').click();await btn('创建文件夹').click()
        assert.equal(await page.locator('.archive .result').count(),0)
        assert.equal(await page.getByText('·',{exact:true}).count(),0)
        await btn('导入目录').click()
        const region=page.getByRole('region',{name:'问题清单'})
        await region.getByText(/共 121 项 · 第 1 至 20 项/).waitFor()
        assert.equal(await region.locator('li').count(),20)
        for(let i=0;i<6;i++)await btn('下一页问题').click()
        await region.getByText('第122行：编号冲突',{exact:true}).waitFor()
        assert.ok(await btn('下一页问题').isDisabled())
        await page.evaluate(()=>window.fixture.importCancel=true)
        await btn('导入目录').click();await region.getByText('第122行：编号冲突',{exact:true}).waitFor()
        await btn('导出 CSV 目录').click();await btn('创建文件夹').click()
        await region.getByText('第122行：编号冲突',{exact:true}).waitFor()
        assert.ok(await btn('导入目录').isVisible())
        assert.equal(await page.getByText('·',{exact:true}).count(),0)
        await btn('校验全部').click();await page.getByText('校验通过，无问题',{exact:true}).waitFor()
        assert.equal(await region.count(),0)
        await btn('套用到当前批次').click();await page.getByText('已著录 1 个文件',{exact:true}).waitFor()
        await page.evaluate(()=>window.fixture.importCancel=false)
        await btn('导入目录').click()
        await region.getByText(/共 121 项 · 第 1 至 20 项/).waitFor()
        await page.setViewportSize({width:390,height:700})
        assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth))
        await btn('任务中心').click()
        const checkboxes = page.locator('label.check')
        assert.ok(await checkboxes.count()>=2)
        assert.ok(await checkboxes.evaluateAll(items=>items.every(i=>getComputedStyle(i).position==='static')))
      })
      await step('invalid numeric drafts stay local; changing tools, correcting and cancelling does not lose work',async()=>{
        await fresh();await pick(['R:/合成/一.png'])
        const tool=page.getByLabel('处理方式'), options=page.locator('details.options')
        const spin=name=>page.getByRole('spinbutton',{name,exact:true})
        const open=async()=>{if(!await options.evaluate(e=>e.open))await options.locator('summary').click()}
        await tool.selectOption('process');await open();await spin('JPG 质量').fill('')
        assert.equal(await spin('JPG 质量').getAttribute('aria-invalid'),'true')
        assert.ok(await btn('处理图片').isDisabled())
        await page.evaluate(()=>window.fixture.nextReceipt='cancel')
        await pick(['R:/合成/一.pdf','R:/合成/二.pdf']);await tool.selectOption('merge');await btn('合并 PDF').click()
        assert.deepEqual(await page.evaluate(()=>window.fixture.submits.map(x=>x.spec)),[{Op:'convert',ConvertOp:'merge'}])
        assert.equal(await page.locator('.receipt').count(),0)
        await page.getByLabel('当前批次').selectOption('1');await tool.selectOption('process');await open()
        assert.equal(await spin('JPG 质量').inputValue(),'')
        await spin('JPG 质量').fill('83');await spin('最大宽度').fill('');await spin('最大宽度').press('Minus')
        assert.ok(await btn('处理图片').isDisabled())
        await spin('最大宽度').press('Backspace');await btn('处理图片').click()
        const spec=await page.evaluate(()=>window.fixture.submits.at(-1).spec)
        assert.deepEqual(Object.keys(spec).sort(),['Image','Op'])
        assert.equal(spec.Image.MaxWidth,0);assert.equal(spec.Image.Gray,false);assert.equal(spec.Image.Quality,83)
        assert.equal(await spin('最大宽度').inputValue(),'')
        await tool.selectOption('qc');await open();await spin('DPI 警告线').fill('90')
        assert.ok(await btn('生成质检报告').isDisabled());assert.match(await page.locator('#process-hint').innerText(),/不能高于/)
        assert.equal(await page.evaluate(()=>window.fixture.reports.length),0)
        await spin('DPI 警告线').fill('200');await spin('空白页 %').fill('0');await btn('生成质检报告').click()
        assert.equal(await page.evaluate(()=>window.fixture.reports[0].options.BlankPercent),0)
      })
      await step('failed reread after real index mutation cannot act on stale file rows; no replay on lost reply',async()=>{
        await fresh();await pick(['R:/合成/A.pdf','R:/合成/B.pdf','R:/合成/C.pdf'])
        await btn('上移 B.pdf').waitFor()
        await page.evaluate(()=>{
          const S=window.fixture,app=window.go.main.App,read=app.Page,move=app.Move
          S.pageFailures=1;S.badReply=false
          app.Page=async(...args)=>{const rows=await read(...args);if(S.pageFailures>0){S.pageFailures--;throw Error('合成读取失败')}return rows}
          app.Move=async(...args)=>{await move(...args);if(S.badReply){S.badReply=false;throw Error('合成回执丢失')}}
        })
        await page.keyboard.press('Tab');await btn('上移 B.pdf').focus();await page.keyboard.press('Enter')
        await btn('重读清单').waitFor()
        assert.equal(await page.locator('.files li').count(),0)
        assert.equal(await page.evaluate(()=>document.activeElement?.textContent?.trim()),'重读清单')
        assert.ok(await btn('合并 PDF').isDisabled())
        assert.deepEqual(await page.evaluate(()=>window.fixture.files[1].map(x=>x.Path.split('/').pop())),['B.pdf','A.pdf','C.pdf'])
        await pick(null);assert.ok(await btn('合并 PDF').isDisabled())
        await btn('重读清单').click();await btn('上移 A.pdf').waitFor()
        assert.equal(await page.evaluate(()=>window.fixture.moves.length),1)
        await page.evaluate(()=>window.fixture.badReply=true)
        await btn('上移 C.pdf').click()
        await page.getByText(/未能确认调整是否生效/).waitFor()
        assert.deepEqual(await page.locator('.files li summary').allTextContents(),['B.pdf','C.pdf','A.pdf'])
        assert.equal(await page.evaluate(()=>window.fixture.moves.length),2)
        await btn('合并 PDF').click();await page.locator('nav [aria-current=page]').filter({hasText:'任务中心'}).waitFor()
      })
      await step('task recovery keeps source indices and contains wide previews',async()=>{
        await fresh()
        await page.evaluate(()=>{
          const Items=Array.from({length:105},(_,i)=>({
            Name:'同名.pdf',Path:'R:/fixture/'+i+'/同名.pdf',Attempts:1,
            Status:[13,101].includes(i)?'failed':'done',Error:'格式错误'+'X'.repeat(120),
            OutputPath:'R:/result/'+i+'.xlsx',
            Preview:i===0?[{Name:'sheet',Rows:[Array(32).fill('长列标题123456')]}]:null
          }))
          const S=window.fixture
          S.receipts=[{ID:'batch',Source:'manual',Name:'合成任务',Status:'failed',Items,Done:103,Failed:2,Pending:0,Running:0}]
          S.retries=[]
          window.go.main.App.BatchTasks=async()=>structuredClone(S.receipts)
          window.go.main.App.RetryBatchItem=async(id,i)=>{S.retries.push([id,i]);throw Error('合成重试错误')}
        })
        await btn('任务中心').click()
        await btn('查看文件').click()
        for(const width of [320,390,780,1160]){
          await page.setViewportSize({width,height:600})
          const scrollWidth=await page.evaluate(()=>document.documentElement.scrollWidth)
          console.log('task layout',width,scrollWidth)
          assert.equal(scrollWidth,width)
          assert.ok(await page.getByRole('region',{name:'表格预览 sheet'}).evaluate(el=>el.scrollWidth>el.clientWidth))
        }
        assert.equal(await btn('继续').count(),0)
        assert.equal(await btn('重试失败文件').count(),1)
        await page.setViewportSize({width:390,height:600})
        await btn('只看失败').click()
        const failures=page.locator('tr').filter({has:btn('重试此文件')})
        assert.equal(await failures.count(),2)
        assert.match(await failures.last().innerText(),/fixture\/101\//)
        await failures.last().getByRole('button').click()
        await failures.last().getByRole('alert').filter({hasText:'合成重试错误'}).waitFor()
        assert.deepEqual(await page.evaluate(()=>window.fixture.retries),[['batch',101]])
        await page.evaluate(()=>{
          const S=window.fixture,t=S.receipts[0]
          t.Status='queued'
          S.events['batch-task']()
        })
        await btn('暂停').waitFor()
        assert.equal(await btn('继续').count(),0)
        assert.equal(await btn('重试此文件').count(),0)
        await page.evaluate(()=>{
          const S=window.fixture,t=S.receipts[0]
          t.Status='done';t.Failed=0;t.Done=105
          t.Items.forEach(item=>item.Status='done')
          S.events['batch-task']()
        })
        await page.getByText('当前没有失败文件').waitFor()
        await btn('只看失败').click()
        assert.equal(await page.locator('table.files tbody tr').count(),105)
      })
    }
    assert.deepEqual(errors,[]);assert.deepEqual(forbidden,[])
    console.log(JSON.stringify({variant:baseline?'baseline':'candidate',passed:cases.length,pageErrors:errors.length,externalRequests:forbidden.length,platform:'Chromium; simulated Wails bridge, synthetic files only'}))
  }finally{await context.close();await browser.close();await new Promise(ok=>serv.close(ok))}
}
main().catch(e=>{console.error(e);process.exitCode=1})
