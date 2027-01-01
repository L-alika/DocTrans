// Offline synthetic acceptance. First build the production Vue files and compile
// desktop/internal/core's test binary. Pass those as [dist] [fixture binary].
// The chooser/Wails IPC is adapted; indexing, persistence and search use real Go.
const assert = require('node:assert/strict')
const fs = require('node:fs/promises')
const path = require('node:path')
const {spawn} = require('node:child_process')
const {createInterface} = require('node:readline')
const {chromium} = require(process.env.DOCTRANS_PLAYWRIGHT_MODULE || 'playwright')
const root = path.resolve(process.argv[2] || path.join(__dirname,'../dist'))
const baseline = process.argv.includes('--baseline')
async function main() {
  const proc=spawn(path.resolve(process.argv[3]),['-test.run=^TestFulltextBrowserFixture$'],{
    env:{...process.env,DOCTRANS_SYNTHETIC_SEARCH_BRIDGE:'1'},stdio:['pipe','pipe','inherit']})
  const lines=createInterface({input:proc.stdout}),queue=[]
  const completed=new Promise((resolve,reject)=>{
    const die=e=>{while(queue.length)queue.shift().reject(e);reject(e)}
    proc.once('error',die);proc.once('exit',c=>c===0?resolve():die(Error('fixture exit '+c)))
  })
  lines.on('line',line=>{
    if(!line.startsWith('FULLTEXT_REPLY '))return
    const q=queue.shift(),msg=JSON.parse(line.slice(15));msg.error?q.reject(Error(msg.error)):q.resolve(msg.value)
  })
  const call=(Op,Text='')=>new Promise((resolve,reject)=>{
    queue.push({resolve,reject});proc.stdin.write(JSON.stringify({Op,Text})+'\n')
  })
  let browser
  try{
    browser=await chromium.launch({headless:true,...(process.env.DOCTRANS_CHROMIUM?{executablePath:process.env.DOCTRANS_CHROMIUM}:{})})
    const page=await browser.newPage({viewport:{width:900,height:700}})
    const origin='http://doctrans.test',requests=[],errors=[]
    page.on('pageerror',e=>errors.push(e.message))
    await page.route('**/*',async route=>{
      const u=new URL(route.request().url())
      if(route.request().method()!=='GET'||u.origin!==origin){requests.push(u.href);return route.abort()}
      const local=path.resolve(root,'.'+(u.pathname==='/'?'/index.html':decodeURIComponent(u.pathname)))
      if(!local.startsWith(root+path.sep))return route.abort()
      await route.fulfill({body:await fs.readFile(local),contentType:({'.html':'text/html; charset=utf-8','.css':'text/css','.js':'application/javascript','.svg':'image/svg+xml'})[path.extname(local)] || 'application/octet-stream'})
    })
    await page.exposeFunction('fixtureIndexCall',call)
    await page.addInitScript(()=>{
      const api={Settings:async()=>({Mode:'quick',Dark:false}),Tasks:async()=>[],BatchTasks:async()=>[],WatchRules:async()=>[],WatchHistory:async()=>[]}
      for(const k of ['FulltextStats','IndexFolder','PruneFulltext','ClearFulltext']) api[k]=()=>window.fixtureIndexCall(k)
      api.SearchFulltext=async q=>{
        const r=await window.fixtureIndexCall('SearchFulltext',q)
        if(window.holdTerm===q){window.holdTerm=null;await new Promise(resolve=>window.releaseSearch=resolve);window.lateDelivered=true}
        return r
      }
      window.go={main:{App:api}}
    })
    await page.goto(origin);const btn=n=>page.getByRole('button',{name:n,exact:true})
    await btn('任务中心').click()
    const box=page.getByPlaceholder('输入关键词，如 保管期限'),hits=page.locator('.hit')
    const search=async q=>{await box.fill(q);await btn('检索').click()}
    const scan=()=>btn('索引文件夹').click()
    const text=s=>page.getByText(s,{exact:false})
    await scan();await text('已索引 1 个文件').waitFor()
    await call('chooseB');await scan();await text('已索引 2 个文件').waitFor()
    await search('合同');await hits.nth(1).waitFor()
    assert.equal(await hits.count(),2);assert.equal(await hits.nth(0).locator('mark').innerText(),'合同')
    assert.equal(await page.getByText('第 2 页',{exact:true}).count(),2)
    assert.ok((await hits.allTextContents()).some(t=>t.includes('甲馆'))&&(await hits.allTextContents()).some(t=>t.includes('乙馆')))
    console.log('PASS 1: Vue folder indexing + Go multi-directory OFD page-2 matches and marked text')
    if(baseline){
      await btn('清空索引').click();await text('已索引 0 个文件').waitFor()
      assert.equal(await hits.count(),2);assert.equal((await call('SearchFulltext','合同')).Total,0)
      console.log('REPRO: previous UI still displays 2 hits after index cleared (Go now returns 0)');return
    }
    await call('markLegacy');await search('合同');await text('旧快照 · 页码待核对').nth(1).waitFor()
    assert.equal(await text('第 2 页').count(),0);assert.equal(await hits.first().locator('mark').innerText(),'合同')
    await call('chooseA');await scan();await text('第 2 页').waitFor();await text('旧快照 · 页码待核对').waitFor()
    await call('chooseB');await scan();await text('第 2 页').nth(1).waitFor();assert.equal(await text('旧快照 · 页码待核对').count(),0)
    console.log('PASS 7: real persisted legacy snapshots keep snippets but never claim page numbers before their own rescan')
    await call('chooseA');await call('rupture');await scan()
    await text('移除失效索引 1 个').waitFor();await text('索引结果：命中 1 处').waitFor()
    assert.equal(await hits.count(),1);assert.match(await hits.first().innerText(),/乙馆/)
    await call('restart');await search('甲馆续签');await text('索引结果：命中 0 处').waitFor()
    console.log('PASS 2: replacement invalidates old text during visible search and after restart')
    await call('chooseB');await call('disconnectB');await scan();await text('已保留上次索引').waitFor()
    await btn('清理失效').click();await text('清理失效条目 0 个').waitFor()
    await search('乙馆归档');await hits.first().waitFor();assert.match(await hits.first().innerText(),/乙馆/)
    await call('reconnectB');await call('restart');assert.equal((await call('SearchFulltext','乙馆归档')).Total,1)
    console.log('PASS 3: unavailable root reported, global cleanup preserves offline cache')
    await page.evaluate(()=>{window.holdTerm='归档'});await search('归档');await page.waitForFunction(()=>!!window.releaseSearch)
    await search('绝无此词');await text('索引结果：命中 0 处').waitFor()
    await page.evaluate(()=>window.releaseSearch());await page.waitForFunction(()=>window.lateDelivered);await page.evaluate(()=>new Promise(done=>requestAnimationFrame(()=>requestAnimationFrame(done))))
    assert.equal(await hits.count(),0);assert.equal(await box.inputValue(),'绝无此词')
    console.log('PASS 4: slow previous search cannot display hits for a different query')
    await search('合同');await hits.first().waitFor()
    await btn('清空索引').click();await text('已索引 0 个文件').waitFor();await text('索引结果：命中 0 处').waitFor()
    assert.equal(await hits.count(),0);await call('restart');assert.equal((await call('SearchFulltext','合同')).Total,0)
    console.log('PASS 5: clear refreshes a visible search; no stale hits after restart')
    assert.equal(await call('verify'),'source hashes unchanged');assert.deepEqual(requests,[]);assert.deepEqual(errors,[])
    console.log('PASS 6: both fixture source hashes kept; no external requests or browser errors')
  }finally{if(browser)await browser.close();proc.stdin.end();await completed;lines.close()}
}
main().catch(e=>{console.error(e);process.exitCode=1})
