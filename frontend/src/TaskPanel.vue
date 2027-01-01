<script setup lang="ts">
import {computed,defineAsyncComponent,nextTick,onMounted,onUnmounted,ref} from 'vue'
import {deliveryBytes} from './taskDelivery'
const TaskDeliveryDialog=defineAsyncComponent(()=>import('./TaskDeliveryDialog.vue'))
import {desktop,type BatchSpec,type BatchTask,type WatchRule,type WatchRuleView,type WatchHistory,type FulltextStats,type SearchResult} from './bridge'
const props = defineProps<{taskId:number; taskReady:boolean; queueAccepting:boolean|null}>()
const api = desktop!
const note = ref(''), result = ref('')
const tasks = ref<BatchTask[]>([])
const pendingActions=ref(new Set<string>())
const taskHeading=ref<HTMLElement>()
const queueBlocked=computed(()=>props.queueAccepting!==true||tasks.value.some(t=>t.ActionsFrozen===true))
const queueGateNotice=computed(()=>props.queueAccepting===null?'暂时无法确认后台任务状态，系统会自动重新检查；目前不提交任务操作。':'后台任务正在安全收尾，已保存的产物保留。结束后可手动继续、重试或核对清单。')
// Worker ownership comes from the controller, not an item-count guess. Old
// paired bridge fixtures/releases without the new field can only infer the
// obvious queued/running states; all new responses carry explicit true/false.
function workerActive(t:BatchTask){return t.WorkerActive??['running','queued'].includes(t.Status)}
function actionPending(t:BatchTask){return pendingActions.value.has(t.ID)}
function wholeBatch(t:BatchTask){return t.Spec?.Op==='convert'}
function sharedBatch(t:BatchTask){return wholeBatch(t)&&t.Items.length>1}
function noWholeWork(t:BatchTask){return wholeBatch(t)&&!t.Pending&&!t.Failed&&!t.Running}
function canContinue(t:BatchTask){
 if(noWholeWork(t))return false
 return t.Status==='paused'||(!workerActive(t)&&(t.Status==='cancelled'||t.Status==='queued'||(t.Status==='failed'&&t.Pending>0)))
}
function canPause(t:BatchTask){return workerActive(t)&&['running','queued'].includes(t.Status)}
function canCancel(t:BatchTask){return ['running','queued','paused'].includes(t.Status)}
function showRetry(t:BatchTask){return t.Status!=='archived'&&!!t.Failed&&!['running','queued'].includes(t.Status)}
function showDelete(t:BatchTask){return !['running','queued','archived'].includes(t.Status)}
function canDeliver(t:BatchTask){return !queueBlocked.value&&!workerActive(t)&&!actionPending(t)&&!['running','queued'].includes(t.Status)&&!!t.Items.length}
function held(t:BatchTask){return queueBlocked.value||workerActive(t)||actionPending(t)}
function taskHint(t:BatchTask){
 if(queueBlocked.value)return ''
 if(t.Status==='paused'&&workerActive(t))return '已暂停，当前处理会收尾。可以继续；如需重试、删除记录或核对交付清单，请先取消并等待处理停止，已保存的产物保留。'
 if(t.Status==='cancelled'&&workerActive(t))return '正在结束当前处理，已保存的产物保留。结束后可核对交付清单，并根据剩余文件继续或重试。'
 if(t.Status==='queued'&&!workerActive(t))return '此任务尚未启动，点击继续即可处理。'
 if(t.Status==='cancelled'&&noWholeWork(t))return '此任务已没有待处理文件，请核对已记录的产物。如需重新生成，请新建任务。'
 return ''
}
function retryLabel(t:BatchTask){return sharedBatch(t)?'重试整批（按原顺序）':t.Pending?'继续并重试失败文件':'重试失败文件'}
const deliveryId=ref('')
let deliveryTrigger:HTMLButtonElement|undefined
function openDelivery(id:string,event:MouseEvent){
 const t=tasks.value.find(t=>t.ID===id)
 if(deliveryId.value||!t||!canDeliver(t))return
 deliveryTrigger=event.currentTarget instanceof HTMLButtonElement?event.currentTarget:undefined
 deliveryId.value=id
}
async function closeDelivery(){deliveryId.value='';await nextTick();if(deliveryTrigger?.isConnected)deliveryTrigger.focus({preventScroll:true});deliveryTrigger=undefined}
const expanded = ref('')
const failedOnly = ref(false)
function toggleFiles(id:string){
  expanded.value=expanded.value===id?'':id
  failedOnly.value=false
  retryError.value=undefined
}
const expandedTask=computed(()=>tasks.value.find(t=>t.ID===expanded.value))
const visibleFiles=computed(()=>{
  // RetryBatchItem addresses the original task, even after filtering.
  const rows=expandedTask.value?.Items.map((item,index)=>({item,index}))??[]
  return failedOnly.value?rows.filter(row=>row.item.Status==='failed'):rows
})
const rules = ref<WatchRuleView[]>([])
const history = ref<WatchHistory[]>([])
const stats = ref<FulltextStats|null>(null)
const query = ref('')
const search = ref<SearchResult|null>(null)
const indexErrors = ref<string[]>([])
const taskLabels:Record<string,string> = {queued:'待处理',running:'运行中',paused:'已暂停',done:'已完成',failed:'有失败',cancelled:'已取消',archived:'旧版只读'}
const itemLabels:Record<string,string> = {pending:'待处理',running:'处理中',done:'成功',failed:'失败'}
function fail(e:unknown){note.value=String(e)}
let taskRevision=0,taskAlive=true
async function loadTasks(){
 const revision=++taskRevision
 try{const rows=await api.BatchTasks();if(taskAlive&&revision===taskRevision)tasks.value=rows}
 catch(e){if(taskAlive&&revision===taskRevision)fail(e)}
}
async function loadRules(){
  try{rules.value=await api.WatchRules();history.value=await api.WatchHistory('')}catch(e){fail(e)}
}
async function loadStats(){try{stats.value=await api.FulltextStats()}catch(e){fail(e)}}
// One pending operation per task. If a keyboard-triggered button disappears
// after the status changes, keep focus on this card without stealing focus
// from a user who has already navigated elsewhere.
async function taskAction(id:string,event:MouseEvent,run:()=>Promise<void>){
 const t=tasks.value.find(t=>t.ID===id)
 if(!t||queueBlocked.value||pendingActions.value.has(id))return
 const button=event.currentTarget instanceof HTMLButtonElement?event.currentTarget:undefined
 const byKeyboard=!!button?.matches(':focus-visible')
 const card=button?.closest<HTMLElement>('[data-task-card]')
 pendingActions.value.add(id)
 try{await run();await loadTasks()}
 finally{
  pendingActions.value.delete(id);await nextTick()
  if(taskAlive&&byKeyboard&&(document.activeElement===document.body||document.activeElement===button)){
   if(button?.isConnected&&!button.disabled)button.focus()
   else if(card?.isConnected)card.querySelector<HTMLElement>('[data-task-title]')?.focus()
   else taskHeading.value?.focus()
  }
 }
}
async function control(id:string,action:string,event:MouseEvent){
 const t=tasks.value.find(t=>t.ID===id)
 if(!t||queueBlocked.value||actionPending(t))return
 const allowed=action==='pause'?canPause(t):action==='resume'?canContinue(t):action==='cancel'?canCancel(t):action==='retry'?showRetry(t)&&!workerActive(t):action==='delete'?showDelete(t)&&!workerActive(t):false
 if(!allowed)return
 await taskAction(id,event,async()=>{
  note.value=''
  try{await api.ControlBatchTask(id,action)}catch(e){fail(e)}
 })
}
const retryError=ref<{id:string;index:number;message:string}>()
async function retryItem(id:string,index:number,event:MouseEvent){
 const t=tasks.value.find(t=>t.ID===id)
 const item=t?.Items[index]
 if(!t||held(t)||sharedBatch(t)||t.Status==='archived'||!item||!['failed','pending'].includes(item.Status))return
 await taskAction(id,event,async()=>{
  retryError.value=undefined;note.value=''
  try{await api.RetryBatchItem(id,index)}
  catch(e){retryError.value={id,index,message:String(e)}}
 })
}
const previewItem = computed(()=>visibleFiles.value.find(row=>row.item.Preview?.length)?.item)

// ---- folder watching ----
const watchOps = [
  {id:'ocr',label:'OCR 双层 PDF'},
  {id:'ofd-double',label:'双层 OFD'},
  {id:'ofd-single',label:'单层 OFD'},
  {id:'process',label:'图片处理（保持格式）'},
  {id:'office-pdf',label:'Office 转 PDF'},
  {id:'office-ofd-double',label:'Office 转双层 OFD'},
  {id:'table',label:'表格识别（Excel）'}
]
function specFor(op:string):BatchSpec{
  const spec:BatchSpec={Op:'ocr',ConvertOp:'',
    Image:{Format:'keep',Quality:92,Scale:100,MaxWidth:0,MaxHeight:0,DPI:0,Gray:false,Trim:false,Enhance:false},
    Ocr:{DPI:300,Deskew:true},Ofd:{Mode:'double',DPI:300,Deskew:true},
    Office:{Output:'pdf',Deskew:true},Table:{Format:'xlsx',Deskew:true}}
  if(op==='ofd-double'){spec.Op='ofd';spec.Ofd.Mode='double'}
  else if(op==='ofd-single'){spec.Op='ofd';spec.Ofd.Mode='single'}
  else if(op==='process')spec.Op='process'
  else if(op==='office-pdf'){spec.Op='office';spec.Office.Output='pdf'}
  else if(op==='office-ofd-double'){spec.Op='office';spec.Office.Output='ofd-double'}
  else if(op==='table')spec.Op='table'
  return spec
}
function opOf(spec:BatchSpec):string{
  if(spec.Op==='ofd')return spec.Ofd.Mode==='double'?'ofd-double':'ofd-single'
  if(spec.Op==='office')return spec.Office.Output==='ofd-double'?'office-ofd-double':'office-pdf'
  return spec.Op
}
const emptyRule=():WatchRule=>({ID:'',Name:'',SourceDir:'',OutputDir:'',Spec:specFor('ocr'),
  Extensions:[],IncludeSubdirs:true,Enabled:true,ScanIntervalSec:15,StableScans:2,
  MaxAttempts:3,Disposition:'keep',ProcessedDir:'',CreatedAt:'',UpdatedAt:'',LastScanAt:'',LastError:''})
const form = ref<WatchRule>(emptyRule())
const formOp = ref('ocr')
const formExt = ref('')
async function pickInto(field:'SourceDir'|'OutputDir'|'ProcessedDir',title:string){
  try{const dir=await api.PickDirectory(title);if(dir)form.value[field]=dir}catch(e){fail(e)}
}
function editRule(view:WatchRuleView){
  form.value=JSON.parse(JSON.stringify(view.Rule))
  formOp.value=opOf(view.Rule.Spec)
  formExt.value=(view.Rule.Extensions||[]).join(',')
}
async function saveRule(){
  if(queueBlocked.value)return
  const rule:WatchRule={...form.value,Spec:specFor(formOp.value),
    Extensions:formExt.value.split(/[,，\s]+/).map(x=>x.trim()).filter(Boolean)}
  try{
    const saved=await api.SaveWatchRule(rule)
    result.value='监控规则已保存：'+saved.Name+(saved.Enabled?'（已启用，自动扫描）':'')
    form.value=emptyRule();formOp.value='ocr';formExt.value=''
    await loadRules()
  }catch(e){fail(e)}
}
async function scanRule(view:WatchRuleView){
  await ruleAction(async()=>{
    const n=await api.ScanWatchNow(view.Rule.ID)
    result.value=n?'已提交 '+n+' 个新文件':'没有新文件（或文件尚未写完）'
  })
}
async function ruleAction(fn:()=>Promise<unknown>,done?:string){
  if(queueBlocked.value)return
  try{await fn();if(done)result.value=done;note.value=''}catch(e){fail(e)}
  await loadRules();await loadTasks()
}

// ---- full-text search ----
const indexing = ref(false)
let searchRevision = 0
function forgetHits(){
  ++searchRevision
  search.value = null
}
async function doSearch(){
  const term=query.value.trim(), revision=++searchRevision
  search.value=null
  if(!term || indexing.value)return
  try{
    const response=await api.SearchFulltext(term)
    if(revision===searchRevision && term===query.value.trim()){
      search.value=response
      note.value=''
    }
  }catch(e){if(revision===searchRevision)fail(e)}
}
async function indexAction(fn:()=>Promise<{Message:string;Errors:string[]|null}>){
  if(indexing.value)return
  const previous=search.value ? query.value.trim() : ''
  let refreshed=false
  indexing.value=true
  forgetHits()
  result.value='';indexErrors.value=[];note.value=''
  try{
    const r=await fn()
    result.value=r.Message;indexErrors.value=r.Errors||[]
    refreshed=true
  }catch(e){fail(e)}
  finally{await loadStats();indexing.value=false}
  if(refreshed && !note.value && previous && previous===query.value.trim())await doSearch()
}
function snippetParts(hit:{Snippet:string;MatchStart:number;MatchLength:number}){
  const runes=[...hit.Snippet]
  return {before:runes.slice(0,hit.MatchStart).join(''),
    match:runes.slice(hit.MatchStart,hit.MatchStart+hit.MatchLength).join(''),
    after:runes.slice(hit.MatchStart+hit.MatchLength).join('')}
}
let timer:number, stopEvent:(()=>void)|undefined
onMounted(async()=>{
  await loadTasks();await loadRules();await loadStats()
  if(!taskAlive)return
  timer=window.setInterval(()=>{loadTasks();loadRules()},1500)
  const rt=window.runtime
  if(rt)stopEvent=rt.EventsOn('batch-task',()=>loadTasks())
})
onUnmounted(()=>{taskAlive=false;++taskRevision;clearInterval(timer);stopEvent?.()})
</script>
<template>
<div class="panel">
<p v-if="note" role="status" class="path">{{note}}</p>
<p v-if="result" class="path result">{{result}}</p>

<h3 ref="taskHeading" tabindex="-1">任务中心</h3>
<p v-if="queueBlocked" role="status" class="hint">{{queueGateNotice}}</p>
<p class="hint">批量转换任务保存在数据目录，关机或退出后可继续：已完成文件跳过，失败可单文件或整批重试。取消保留已完成产物。</p>
<p v-if="!tasks.length" class="hint">暂无任务。在其他工具里开始批量转换后，任务会出现在这里。</p>
<div v-for="t in tasks" :key="t.ID" class="card" data-task-card>
<div class="row">
<b tabindex="-1" data-task-title>{{t.Name}}</b><span class="badge">{{taskLabels[t.Status]}}</span>
<span v-if="t.WholeOutcome==='no-gain'">无收益，未生成副本（{{t.Items.length}} 个原件）</span><span v-else>处理完成 {{t.Done}} · 失败 {{t.Failed}} · 待处理 {{t.Pending+t.Running}} / 共 {{t.Items.length}}</span>
<span class="hint">{{t.CreatedAt}}{{t.Source.startsWith('watch:')?' · 文件夹监控':''}}</span>
</div>
<div class="bar"><i :style="{width:(t.Items.length?Math.round((t.Done+t.Failed)*100/t.Items.length):0)+'%'}"></i></div>
<p class="path">{{t.Message}}</p>
<div class="row">
<button v-if="canPause(t)" :disabled="queueBlocked||actionPending(t)" @click="control(t.ID,'pause',$event)">暂停</button>
<button v-if="canContinue(t)||(t.Status==='cancelled'&&!noWholeWork(t))" class="primary" :disabled="queueBlocked||actionPending(t)||!canContinue(t)" @click="control(t.ID,'resume',$event)">继续</button>
<button v-if="showRetry(t)" :class="{primary:t.Status==='failed'&&!t.Pending}" :disabled="held(t)" @click="control(t.ID,'retry',$event)">{{retryLabel(t)}}</button>
<button v-if="canCancel(t)" :disabled="queueBlocked||actionPending(t)" @click="control(t.ID,'cancel',$event)">取消</button>
<button v-if="showDelete(t)" :disabled="held(t)" @click="control(t.ID,'delete',$event)">删除记录</button>
<button :aria-expanded="expanded===t.ID" @click="toggleFiles(t.ID)">{{expanded===t.ID?'收起文件':'查看文件'}}</button>
<button :disabled="!canDeliver(t)" @click="openDelivery(t.ID,$event)">核对并导出交付清单</button>
<span class="hint">{{t.OutputDir}}</span>
</div>
<p v-if="actionPending(t)" role="status" class="hint">正在提交任务操作，请稍等…</p>
<p v-if="taskHint(t)" role="status" class="hint">{{taskHint(t)}}</p>
<p v-if="sharedBatch(t)&&t.Failed" class="hint">此任务按原文件顺序整批处理，不能单独重试一份。请修好错误后明确重试整批；如果提示原件已变动，请重新选择文件并新建任务。原件和已保存产物保留，不覆盖已有文件。</p>
<template v-if="expanded===t.ID">
<div v-if="t.Failed||failedOnly" class="row">
<button :aria-pressed="failedOnly" @click="failedOnly=!failedOnly">只看失败</button>
<span role="status">{{failedOnly&&!visibleFiles.length?'当前没有失败文件':'显示 '+visibleFiles.length+' / '+t.Items.length+' 个文件'}}</span>
</div>
<table v-if="visibleFiles.length" class="grid files"><thead><tr><th>文件</th><th>状态</th><th>尝试</th><th>产物 / 错误</th><th>操作</th></tr></thead>
<tbody><tr v-for="{item,index} in visibleFiles" :key="item.Path+index">
<td :title="item.Path">{{item.Name}}<div v-if="item.Status==='failed'" class="hint">{{item.Path}}</div></td>
<td>{{t.WholeOutcome==='no-gain'&&item.Status==='done'?'无收益跳过':itemLabels[item.Status]}}</td><td>{{item.Attempts}} 次</td>
<td class="path">{{item.Status==='failed'?item.Error:t.WholeOutcome==='no-gain'?'未生成副本':t.Products?.length?'整批共享产物见下方':item.OutputPath}}
<div v-if="retryError?.id===t.ID&&retryError.index===index&&!['done','running'].includes(item.Status)" role="alert">重试未提交：{{retryError.message}}</div></td>
<td><button v-if="!sharedBatch(t)&&(item.Status==='failed'||item.Status==='pending')&&!['running','queued','archived'].includes(t.Status)" :disabled="held(t)" @click="retryItem(t.ID,index,$event)">重试此文件</button></td>
</tr></tbody></table>
<div v-if="t.Products?.length" class="batch-products" aria-label="整批产物记录">
 <b>整批产物记录 · {{t.Products.length}} 件（不按原件重复计算）</b>
 <p class="hint">历史路径，不代表文件现在仍存在；可核对并导出交付清单。</p>
 <p v-for="product in t.Products" :key="product.Path" class="path"><strong>{{product.Name}}</strong> · {{product.Pages}} 页 · {{deliveryBytes(product.Bytes)}}<br><span class="location">{{product.Path}}</span></p>
</div>
<template v-if="previewItem&&previewItem.Preview">
<b>表格预览：{{previewItem.Name}}</b>
<div v-for="sheet in previewItem.Preview" :key="sheet.Name" class="preview-scroll" tabindex="0" role="region" :aria-label="'表格预览 '+sheet.Name">
<table class="grid preview"><tbody>
<tr v-for="(row,i) in sheet.Rows" :key="i"><td v-for="(cell,j) in row" :key="j">{{cell}}</td></tr>
</tbody></table>
</div>
</template>
</template>
</div>

<h3>文件夹监控自动转换</h3>
<p class="hint">监控目录出现新文件后，待文件写完（大小与修改时间稳定）自动转换到输出目录；同一文件不重复处理，失败按次数上限重试。输出目录不能与监控目录嵌套。</p>
<div v-for="view in rules" :key="view.Rule.ID" class="card">
<div class="row"><b>{{view.Rule.Name}}</b>
<span class="badge">{{view.Rule.Enabled?'监控中':'已停用'}}</span>
<span>已转换 {{view.Done}} · 处理中 {{view.Submitted}} · 失败 {{view.Failed}}</span><span v-if="view.ArchiveIssues" role="status">归档副本待核对 {{view.ArchiveIssues}} 项，请查看处理记录；原件已保留。</span>
<span class="hint">最近扫描 {{view.Rule.LastScanAt||'—'}}</span></div>
<p class="path">{{view.Rule.SourceDir}} → {{view.Rule.OutputDir}}</p>
<p v-if="view.Rule.DispositionNotice" class="path" role="status">{{view.Rule.DispositionNotice}}</p>
<p v-if="view.Rule.Disposition==='archive-copy'" class="hint">另存已核验的归档副本；原件始终保留在监控目录。</p>
<p v-if="view.Rule.LastError" class="path">{{view.Rule.LastError}}</p>
<div class="row">
<button :disabled="queueBlocked" @click="ruleAction(()=>api.SetWatchEnabled(view.Rule.ID,!view.Rule.Enabled))">{{view.Rule.Enabled?'停用':'启用'}}</button>
<button :disabled="queueBlocked" @click="scanRule(view)">立即扫描</button>
<button v-if="view.Failed" :disabled="queueBlocked" @click="ruleAction(()=>api.RetryWatchFailed(view.Rule.ID),'已重新提交失败文件')">重试失败</button>
<button @click="editRule(view)">编辑</button>
<button :disabled="queueBlocked" @click="ruleAction(()=>api.DeleteWatchRule(view.Rule.ID),'规则已删除（已转换产物保留）')">删除规则</button>
</div>
</div>
<div class="opts">
<label>规则名（可空）<input v-model="form.Name" placeholder="自动生成"></label>
<label>转换方式<select v-model="formOp"><option v-for="op in watchOps" :key="op.id" :value="op.id">{{op.label}}</option></select></label>
<label>扩展名（可空，逗号分隔）<input v-model="formExt" placeholder="jpg,png,pdf"></label>
<label>扫描间隔（秒）<input type="number" min="2" max="3600" v-model.number="form.ScanIntervalSec"></label>
<label>稳定确认次数<input type="number" min="1" max="10" v-model.number="form.StableScans"></label>
<label>最大尝试次数<input type="number" min="1" max="10" v-model.number="form.MaxAttempts"></label>
<label>处理后源文件<select v-model="form.Disposition">
<option value="keep">保留原处</option><option value="archive-copy">另存已核验的归档副本（原件保留）</option></select></label>
<label class="check"><input type="checkbox" v-model="form.IncludeSubdirs">包含子目录</label>
<label class="check"><input type="checkbox" v-model="form.Enabled">启用</label>
</div>
<div class="row">
<button @click="pickInto('SourceDir','选择监控目录')">选择监控目录</button><span class="path">{{form.SourceDir||'未选择'}}</span>
</div>
<div class="row">
<button @click="pickInto('OutputDir','选择输出目录（产物直接归档到这里）')">选择输出目录</button><span class="path">{{form.OutputDir||'未选择'}}</span>
</div>
<div class="row" v-if="form.Disposition==='archive-copy'">
<button @click="pickInto('ProcessedDir','选择已处理目录')">选择已处理目录</button><span class="path">{{form.ProcessedDir||'未选择'}}</span>
</div>
<div class="row">
<button class="primary" :disabled="queueBlocked" @click="saveRule">{{form.ID?'保存修改':'新建监控规则'}}</button>
<button v-if="form.ID" @click="form=emptyRule();formOp='ocr';formExt=''">取消编辑</button>
</div>
<template v-if="history.length">
<b>最近动态</b>
<ul class="issues"><li v-for="(h,i) in history.slice(0,20)" :key="i">
{{h.At}} · {{h.RuleName}} · {{h.Path?h.Path.split(/[\\/]/).pop()+' · ':''}}{{h.Message}}</li></ul>
</template>

<h3>全文检索</h3>
<p class="hint">检索本机已建索引的 PDF / OFD 文字，不上传。新产物自动加入；原件替换后，请重新索引文件夹。目录离线时保留上次结果。空格表示同页同时命中，引号表示短语。</p>
<p class="hint" v-if="stats">已索引 {{stats.Docs}} 个文件、{{stats.Pages}} 页、约 {{stats.Chars}} 字<span v-if="stats.UnverifiedDocs">；另有 {{stats.UnverifiedDocs}} 份旧快照的页数未核对，请重新索引。</span></p>
<div class="row">
<input v-model="query" aria-label="检索关键词" placeholder="输入关键词，如 保管期限" @input="forgetHits" @keyup.enter="doSearch" style="width:260px">
<button class="primary" :disabled="indexing || !query.trim()" @click="doSearch">检索</button>
<button :disabled="indexing || !taskReady" @click="indexAction(()=>api.IndexBatch(props.taskId))">索引当前批次</button>
<button :disabled="indexing" @click="indexAction(()=>api.IndexFolder())">索引文件夹</button>
<button :disabled="indexing" @click="indexAction(async()=>({Message:'清理失效条目 '+(await api.PruneFulltext())+' 个',Errors:null}))">清理失效</button>
<button :disabled="indexing" @click="indexAction(async()=>{await api.ClearFulltext();return{Message:'索引已清空',Errors:null}})">清空索引</button>
</div>
<p v-if="indexing" class="hint" role="status">正在核实本机索引…</p>
<ul v-if="indexErrors.length" class="issues"><li v-for="(s,i) in indexErrors" :key="i">{{s}}</li></ul>
<template v-if="search">
<p class="hint" role="status">索引结果：{{search.Message}}{{search.Total>search.Hits.length?'（只显示前 '+search.Hits.length+' 处）':''}}</p>
<div v-for="(hit,i) in search.Hits" :key="i" class="hit">
<b>{{hit.Name}}</b><span class="badge">{{hit.PageUnverified?'旧快照 · 页码待核对':hit.Page?'第 '+hit.Page+' 页':'文件名命中'}}</span>
<span v-if="hit.Page" class="hint">本页命中 {{hit.Count}} 次</span>
<p>{{snippetParts(hit).before}}<mark>{{snippetParts(hit).match}}</mark>{{snippetParts(hit).after}}</p>
<p class="path hint">{{hit.Path}}</p>
</div>
</template>
<TaskDeliveryDialog v-if="deliveryId" :id="deliveryId" @close="closeDelivery"/>
</div>
</template>
<style scoped>
.panel{margin-top:16px;font-size:13px;text-align:left}
.batch-products{border:1px solid var(--border,#ccc);border-radius:8px;padding:9px;margin:10px 0}.batch-products p{margin:6px 0}.location{user-select:text;overflow-wrap:anywhere}
.panel h3{margin:20px 0 8px;font-size:15px}
.row{display:flex;flex-wrap:wrap;gap:10px;align-items:center;margin:8px 0}
.opts{display:flex;flex-wrap:wrap;gap:12px;align-items:end;margin:8px 0}
.opts label{display:flex;flex-direction:column;gap:4px;color:var(--muted)}
.opts label.check{flex-direction:row;align-items:center;color:var(--ink);padding-bottom:8px}
.panel input,.panel select{min-height:34px;padding:0 8px;border:1px solid var(--border,#ccc);border-radius:8px;background:transparent;color:var(--ink)}
.card{border:1px solid var(--border,#ccc);border-radius:12px;padding:12px 14px;margin:10px 0}
.badge{color:var(--red);background:var(--tint);border-radius:999px;padding:2px 10px;font-size:12px}
.bar{height:6px;border-radius:3px;background:var(--tint);overflow:hidden;margin:6px 0}
.bar i{display:block;height:100%;background:var(--red);transition:width .3s}
.grid{border-collapse:collapse;width:100%;margin:8px 0}
.grid th,.grid td{border:1px solid var(--border,#ccc);padding:4px 6px;text-align:left;font-weight:normal}
.preview-scroll{overflow-x:auto}
.opts label,.panel input,.panel select{max-width:100%;min-width:0}
.card button{padding:4px 10px;min-height:34px;border-radius:8px}
.card button:disabled{opacity:.52;cursor:default}.card [data-task-title]:focus,.panel h3:focus{outline:2px solid var(--red);outline-offset:3px}.card button[aria-pressed=true]{color:var(--red);background:var(--tint);border-color:var(--red)}
.files td{user-select:text}
.files .hint,.card .row [role=status]{margin:0;color:var(--muted)}
.files [role=alert]{color:var(--red)}
.files th,.files button{white-space:nowrap}
.files th:first-child{width:32%}
@media(max-width:680px){
  .files,.files tbody{display:block}
  .files thead{position:absolute;clip-path:inset(50%);width:1px;height:1px;overflow:hidden}
  .files tr{display:flex;flex-wrap:wrap;align-items:center;gap:4px 12px;border-top:1px solid var(--edge);padding:10px 0}
  .files td{border:0;padding:0;min-width:0}
  .files td:first-child,.files td.path{flex-basis:100%}
  .files td:empty{display:none}
}
.preview td{white-space:nowrap}
.issues{max-height:24vh;overflow:auto;margin:8px 0;padding-left:18px;color:var(--muted)}
.result{padding:10px;background:var(--tint);border-radius:10px;user-select:text;color:var(--ink)}
.hit{border-bottom:1px solid var(--border,#ccc);padding:8px 0}
.hit p{margin:4px 0}
.hit mark{background:var(--tint);color:var(--red);padding:0 2px}
.path{overflow-wrap:anywhere}
</style>
