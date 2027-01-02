<script setup lang="ts">
import { computed, defineAsyncComponent, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { ArrowRightLeft, ChevronDown, ChevronUp, FolderOpen, Moon, Plus, Sun } from 'lucide-vue-next'
import { desktop, type Task, type Row, type Settings, type OcrOptions, type OcrStatus, type OfdOptions, type OfficeOptions, type OfficeStatus, type QcReport, type TableOptions } from './bridge'
import { checkImageBatch, imageProblem, leaf, modes, recommend, toolGroups, tools, type Mode, type Tool } from './conversionDesk'
import ToolFinder from './ToolFinder.vue'
import DraftNumber from './DraftNumber.vue'
import {checkImage,checkQc,qcDefaults,queueInput,type ImageDraft,type QcDraft,type ParameterField} from './conversionParameters'
import ConversionPresets from './ConversionPresets.vue'
import type {ConversionPreset, PresetOptions} from './bridge'
import ArchivePanel from './ArchivePanel.vue'
import TaskPanel from './TaskPanel.vue'
import ReleasePanel from './ReleasePanel.vue'

const api = desktop!
const PageEditor = defineAsyncComponent(() => import('./PageEditor.vue'))
const PDFComparison = defineAsyncComponent(() => import('./PDFComparison.vue'))
const ScanCompressionPanel = defineAsyncComponent(() => import('./ScanCompressionPanel.vue'))
const scanCompressionEditor=ref(0),scanCompressButton=ref<HTMLButtonElement>()
const comparison = ref(0)
const PageNumbersPanel = defineAsyncComponent(() => import('./PageNumbersPanel.vue'))
const numberEditor = ref(0)
const TextReviewPanel = defineAsyncComponent(() => import('./TextReviewPanel.vue'))
const textEditor=ref(0)
const finderOpen=ref(false)
const DuplexMerge = defineAsyncComponent(() => import('./DuplexMerge.vue'))
const duplexEditor=ref(0),mergeStyle=ref<'standard'|'duplex'>('standard')
type View = 'convert' | 'tasks' | 'archive' | 'release'
const views: {id: View; title: string}[] = [
  {id:'convert',title:'文档转换'}, {id:'tasks',title:'任务中心'}, {id:'archive',title:'档案著录'}, {id:'release',title:'授权与更新'}
]
const view = ref<View>('convert'), manual = ref<Tool | ''>(''), editor = ref(0)
const editorActive=computed(()=>!!(editor.value||numberEditor.value||duplexEditor.value||comparison.value||scanCompressionEditor.value||textEditor.value))
const modalActive=computed(()=>editorActive.value||finderOpen.value)
const convertButton=ref<HTMLButtonElement>(),toolSelector=ref<HTMLSelectElement>()
async function closeEditor(which:'pages'|'numbers'|'duplex'|'compare'|'scan-compress'|'text'){
  if(which==='pages')editor.value=0
  if(which==='numbers')numberEditor.value=0
  if(which==='text')textEditor.value=0
  if(which==='duplex')duplexEditor.value=0
  if(which==='compare')comparison.value=0
  if(which==='scan-compress')scanCompressionEditor.value=0
  await nextTick()
  if(modalActive.value)return
  const target=which==='scan-compress'&&scanCompressButton.value&&!scanCompressButton.value.disabled?scanCompressButton.value:convertButton.value&&!convertButton.value.disabled?convertButton.value:toolSelector.value
  target?.focus({preventScroll:true})
}
const pref = ref<Settings>({Mode:'quick',Dark:false}), ready = ref(false)
const tasks = ref<Task[]>([]), rows = ref<Row[]>([]), selected = ref(0), offset = ref(0)
const task = computed(() => tasks.value.find(t => t.ID === selected.value))
const recommended = computed(() => recommend(pref.value.Mode, task.value))
const active = computed(() => tools.find(t => t.id === (manual.value || recommended.value)) || tools[0])
const sourceReady = computed(() => !!task.value && task.value.Status === 'done' && task.value.Count > 0 && currentPageReady.value)
const busy = ref(false), picking = ref(false), ordering = ref(false), runtimeChecking=ref(false), blocked = computed(() => busy.value || picking.value || ordering.value || runtimeChecking.value)
// The safe-close drain may outlive a denied native close dialog. Do not
// infer readiness from the visible task list (it may even be empty).
const queueAccepting=ref<boolean|null>(typeof api.TaskQueueAccepting==='function'?null:true)
const queueGateMessage=computed(()=>queueAccepting.value===false?'后台任务正在安全收尾，结束后可手动继续或新建任务。':queueAccepting.value===null?'暂时无法确认后台任务是否可接收，请稍等；系统会自动重新检查。':'')
let queueChecking=false,queuePollAt=0
async function refreshQueueGate(){
 if(!healthAlive||queueChecking||typeof api.TaskQueueAccepting!=='function')return
 queueChecking=true
 try{
  const v=await api.TaskQueueAccepting()
  if(healthAlive)queueAccepting.value=typeof v==='boolean'?v:null
 }catch{if(healthAlive)queueAccepting.value=null}
 finally{queueChecking=false}
}
const note = ref(''), result = ref(''), resultDir = ref(''), progress = ref('')
const pageError = ref(''), pageBusy = ref(false)
const retryPageButton=ref<HTMLButtonElement>()
const currentPageReady=computed(()=>!pageBusy.value&&!pageError.value&&!!task.value&&rows.value.length===Math.min(100,task.value.Count-offset.value))
const modeDetail = computed(() => modes.find(m => m.id === pref.value.Mode)?.detail)
const labels = {queued:'等待中',running:'扫描中',paused:'已暂停',done:'已扫描',cancelled:'已取消'}
const size = (n:number) => n < 1048576 ? Math.ceil(n/1024) + ' KB' : (n/1048576).toFixed(1) + ' MB'
const ocrOpts = ref<OcrOptions>({DPI:300,Deskew:true})
const ofdOpts = ref<OfdOptions>({Mode:'double',DPI:300,Deskew:true})
const officeOpts = ref<OfficeOptions>({Output:'pdf',Deskew:true})
const qcOpts = ref<QcDraft>({...qcDefaults})
const tableOpts = ref<TableOptions>({Format:'xlsx',Deskew:true})
const imageOpts = ref<ImageDraft>({Format:'keep',Quality:92,Scale:100,MaxWidth:0,MaxHeight:0,DPI:0,Gray:false,Trim:false,Enhance:false})
const ocrStatus = ref<OcrStatus|null>(null), officeStatus = ref<OfficeStatus|null>(null)
const ocrError = ref(''), officeError = ref(''), ocrChecking = ref(false), officeChecking = ref(false)
const qcReport = ref<QcReport|null>(null)
const mainView = ref<HTMLElement>(), filesElement = ref<HTMLOListElement>(), toolOptionsOpen = ref(false)

const needsOffice = computed(() => view.value === 'convert' && active.value.id === 'office')
const needsOcr = computed(() => view.value === 'convert' && (['ocr','table'].includes(active.value.id) ||
  (active.value.id === 'ofd' && ofdOpts.value.Mode === 'double') || (needsOffice.value && officeOpts.value.Output === 'ofd-double')))
// A previous component query can still be returning after the user leaves
// and re-enters this tool (e.g. after repairing a portable component). Invalidate
// its observation on departure; serialize a fresh query instead of overlapping
// probes or displaying a stale positive result.
let healthAlive=true,ocrRevision=0,officeRevision=0
async function checkOcr(){
  if(!healthAlive||!needsOcr.value)return
  ++ocrRevision;ocrError.value='';ocrStatus.value=null
  if(ocrChecking.value)return
  ocrChecking.value=true
  try{
    let request:number
    do{
      request=ocrRevision
      try{const r=await api.OcrStatus();if(healthAlive&&needsOcr.value&&request===ocrRevision)ocrStatus.value=r}
      catch{if(healthAlive&&needsOcr.value&&request===ocrRevision)ocrError.value='无法读取 OCR 组件状态。'}
    }while(healthAlive&&needsOcr.value&&request!==ocrRevision)
  }finally{ocrChecking.value=false}
}
async function checkOffice(){
  if(!healthAlive||!needsOffice.value)return
  ++officeRevision;officeError.value='';officeStatus.value=null
  if(officeChecking.value)return
  officeChecking.value=true
  try{
    let request:number
    do{
      request=officeRevision
      try{const r=await api.OfficeStatus();if(healthAlive&&needsOffice.value&&request===officeRevision)officeStatus.value=r}
      catch{if(healthAlive&&needsOffice.value&&request===officeRevision)officeError.value='无法读取 Office 组件状态。'}
    }while(healthAlive&&needsOffice.value&&request!==officeRevision)
  }finally{officeChecking.value=false}
}
watch(needsOcr,on=>{
  if(on)void checkOcr()
  else{++ocrRevision;ocrStatus.value=null;ocrError.value=''}
},{immediate:true})
watch(needsOffice,on=>{
  if(on)void checkOffice()
  else{++officeRevision;officeStatus.value=null;officeError.value=''}
},{immediate:true})
const ocrHint = computed(() => ocrError.value || ocrStatus.value?.Message || (ocrChecking.value ? '正在检查 OCR 组件…' : '无法确定 OCR 组件状态。'))
const officeHint = computed(() => officeError.value || officeStatus.value?.Message || (officeChecking.value ? '正在检查 Office 组件…' : '无法确定 Office 组件状态。'))
const imageParams=computed(()=>checkImage(imageOpts.value))
const qcParams=computed(()=>checkQc(qcOpts.value))
const parameterIssue=computed(()=>active.value.id==='process'?imageParams.value.issue:active.value.id==='qc'?qcParams.value.issue:null)
function fieldHint(field:ParameterField){
  return parameterIssue.value?.fields.includes(field)
    ? {'aria-invalid':true,'aria-describedby':reason.value===parameterIssue.value.message?'process-hint':'parameter-hint'}
    : {}
}
const reason = computed(() => {
  if(queueGateMessage.value)return queueGateMessage.value
  if(pageError.value)return '未读取到文件清单，请重试。'
  const t=task.value
  if(!t)return '先选择文件或文件夹。'
  if(t.Status!=='done')return t.Status==='cancelled'?'本批次扫描已取消，请重新选择文件。':t.Status==='paused'?'继续扫描后即可处理。':'正在准备文件清单…'
  if(!t.Count)return '本批次没有可处理的文件，请选择其他文件。'
  if(!currentPageReady.value)return '正在读取文件清单…'
  if(!manual.value && !recommended.value)return '此批次不适合直接转换。请按文件类型分批，或选择具体工具。'
  const k=t.ByKind ?? {}, visual=(k['图片']||0)+(k.PDF||0)===t.Count
  const id=active.value.id
  if(id==='images')return k['图片']===t.Count?imageProblem(rows.value):'图片合成 PDF 仅支持 JPG、PNG，请按类型分批。'
  if(id==='process')return k['图片']===t.Count?(imageParams.value.issue?.message||''):'图片处理仅接受图片，请按类型分批。'
  if(id==='office' && k.Office!==t.Count)return 'Office 导出仅接受 Office 文档，请按类型分批。'
  if(['ocr','ofd','qc','table'].includes(id) && !visual)return '请单独选择图片或 PDF。'
  if(needsOffice.value && !officeStatus.value?.Ready)return officeHint.value
  if(needsOcr.value && !ocrStatus.value?.Ready)return ocrHint.value
  if(id==='qc')return qcParams.value.issue?.message||''
  if(['office','ocr','ofd','table'].includes(id))return ''
  if(active.value.id==='compare')return k.PDF===2&&t.Count===2?'':'PDF 视觉对比需要恰好两份 PDF。'
  if(id==='text-review')return t.Count===1&&(k.PDF===1||k.OFD===1)?'':'查看文字层需要单独选择一份 PDF 或 OFD。'
  if(k.PDF!==t.Count)return '此工具只接受 PDF，请按类型分批。'
  return id==='merge' ? (mergeStyle.value==='duplex'&&t.Count!==2?'正反面合并仅接受两份 PDF。':t.Count<2?'合并至少需要两份 PDF。':'') : (t.Count!==1?'此工具每次处理一份 PDF。':'')
})
const hasOptions = computed(() => ['process','ocr','ofd','office','qc','table'].includes(active.value.id))
const hasChoice = computed(() => !!manual.value || !!recommended.value)
const actionText = computed(() => active.value.id==='merge'&&mergeStyle.value==='duplex'?'核对正反面页序':active.value.id==='office'?'导出 '+(officeOpts.value.Output==='pdf'?'PDF':'OFD'):active.value.action)
const outputHint = computed(() => active.value.id==='merge'&&mergeStyle.value==='duplex'?'核对两份 PDF 的正反面和扫描顺序，逐页交错生成新文件。':active.value.id==='office' ?
  (officeOpts.value.Output==='pdf'?'输出为 PDF，保留文档原有文字。':officeOpts.value.Output==='ofd-single'?'输出为单层 OFD，不做 OCR。':'输出为双层 OFD，含 OCR 文字层。') :
  active.value.id==='ofd'?(ofdOpts.value.Mode==='double'?'输出为双层 OFD，含 OCR 文字层。':'输出为单层 OFD，不做 OCR。'):
  active.value.detail)
function fail(e:unknown){note.value=String(e)}
function resetFeedback(){note.value='';result.value='';resultDir.value='';qcReport.value=null}
async function navigate(to:View, focus=false){
  if(modalActive.value||(blocked.value && !focus))return
  view.value=to
  if(focus){await nextTick();mainView.value?.focus({preventScroll:true});mainView.value?.scrollIntoView({block:'start'})}
}
let saving=Promise.resolve()
function update(change:Partial<Settings>){
  const value={...pref.value,...change}
  pref.value=value;document.documentElement.dataset.theme=value.Dark?'dark':'light'
  if(ready.value)saving=saving.then(()=>api.Save(value)).catch(fail)
}
function changeMode(mode:Mode){
  if(blocked.value||modalActive.value)return
  manual.value='';mergeStyle.value='standard';toolOptionsOpen.value=false;officeOpts.value.Output='pdf';resetFeedback();update({Mode:mode})
}
function changeTool(id:Tool|''){
  if(blocked.value||editorActive.value)return
  manual.value=id;mergeStyle.value='standard';if(!id)officeOpts.value.Output='pdf';toolOptionsOpen.value=false;resetFeedback()
}
let revision=0, pageKey='', timer:number
let stopDrop:(()=>void)|undefined, stopError:(()=>void)|undefined, stopStep:(()=>void)|undefined
function invalidatePage(keepRows=false){
  if(!keepRows)rows.value=[]
  pageKey='';pageError.value=''
}
async function refresh(keepRows=false){
  const n=++revision
  try {
    const data=await api.Tasks()
    if(n!==revision)return
    tasks.value=data || []
    if(!task.value&&!modalActive.value){mergeStyle.value='standard';selected.value=tasks.value.at(-1)?.ID||0;offset.value=0;invalidatePage()}
    const t=task.value
    if(!t){invalidatePage();return}
    const start=offset.value, expected=Math.min(100,t.Count-start)
    const key=[t.ID,start,Math.min(t.Count,start+100)].join('/')
    if(key===pageKey&&!pageError.value)return
    invalidatePage(keepRows)
    if(!t.Count){pageKey=key;return}
    pageBusy.value=true
    const page=await api.Page(t.ID,start)
    if(n!==revision)return
    if(!Array.isArray(page)||(t.Status==='done'&&page.length!==expected))throw Error('返回的文件清单不完整')
    rows.value=page;pageKey=key
  } catch(e){
    if(n===revision){
      // If a move applied before the read failed, the old rows no longer
      // describe the native queue. Never retain actionable stale indices.
      invalidatePage();pageError.value=String(e)
    }
  } finally {if(n===revision)pageBusy.value=false}
}
function select(id:number,start=0){
  if(!id)return
  if(selected.value!==id){resetFeedback();mergeStyle.value='standard'}
  selected.value=id;offset.value=start;invalidatePage();pageBusy.value=true;void refresh()
}
async function rereadPage(){
  if(blocked.value||pageBusy.value)return
  const keyboard=document.activeElement===retryPageButton.value&&retryPageButton.value?.matches(':focus-visible')
  const id=selected.value
  pageBusy.value=true
  await refresh()
  if(keyboard&&id===selected.value&&!modalActive.value){
    await nextTick()
    if(pageError.value){retryPageButton.value?.focus();return}
    const target=filesElement.value?.closest('details')?.querySelector<HTMLElement>('summary')||toolSelector.value
    target?.focus({preventScroll:true})
  }
}
async function pick(folder:boolean){
  if(blocked.value||modalActive.value)return
  picking.value=true
  try { const id=await api.Pick(folder); if(id)select(id) } catch(e){fail(e)} finally {picking.value=false}
}
function openShortcut(event:KeyboardEvent){
  if(event.defaultPrevented || event.isComposing || event.keyCode===229 || event.repeat || !event.ctrlKey ||
     event.altKey || event.metaKey || event.key.toLowerCase()!=='o' || view.value!=='convert' || modalActive.value)return
  const target=event.target
  if(target instanceof Element && target.closest('input:not([type=radio]),textarea,select,[contenteditable=true],dialog'))return
  event.preventDefault()
  if(!blocked.value)void pick(event.shiftKey)
}
async function move(index:number,delta:number){
  if(blocked.value||!sourceReady.value)return
  const id=selected.value, target=index+delta, source=rows.value[index-offset.value]?.Path
  if(!source)return
  const byKeyboard=document.activeElement instanceof Element && document.activeElement.matches(':focus-visible')
  ordering.value=true
  note.value=''
  ++revision;pageBusy.value=true;invalidatePage(true)
  let unknown=false
  try {await api.Move(id,index,delta)}
  catch{unknown=true}
  try {
    if(id!==selected.value)return
    // A rejected bridge reply does not prove the native operation failed.
    // Reload once after either outcome; never replay an index mutation.
    const nextOffset=Math.floor((unknown?index:target)/100)*100
    const keepRows=offset.value===nextOffset
    offset.value=nextOffset
    ++revision;invalidatePage(keepRows)
    if(unknown)note.value='未能确认调整是否生效，请核对重新读取的文件顺序后再操作。'
    await refresh(keepRows)
  }finally{ordering.value=false}
  if(byKeyboard && id===selected.value){
    await nextTick()
    if(pageError.value){retryPageButton.value?.focus();return}
    const actual=rows.value.findIndex(row=>row.Path===source)
    const row=actual<0?null:filesElement.value?.querySelector('[data-file-index="'+(actual+offset.value)+'"]')
    const button=row?.querySelector<HTMLButtonElement>('button[data-shift="'+delta+'"]:enabled') || row?.querySelector<HTMLButtonElement>('button:enabled')
    const fallback=filesElement.value?.closest('details')?.querySelector<HTMLElement>('summary')
    ;(button||fallback)?.focus()
  }
}
async function control(action:string){
  if(blocked.value)return
  ordering.value=true
  try {await api.Control(selected.value,action);resetFeedback();await refresh()}catch(e){fail(e)}finally{ordering.value=false}
}
async function clear(){try{await api.ClearCache();note.value='文件信息缓存已清理，原文件和记录保留。'}catch(e){fail(e)}}
// A portable set of options, not a restored task. Files and the final action
// stay under the user's control, and normal conversion guards still apply.
const presetDraft = computed<PresetOptions | null>(() => {
  if (!hasChoice.value) return null
  switch(active.value.id) {
    case 'process': return imageParams.value.value?{tool:'process',image:imageParams.value.value}:null
    case 'ocr': return {tool:'ocr',ocr:{...ocrOpts.value}}
    case 'ofd': return {tool:'ofd',ofd:{...ofdOpts.value}}
    case 'office': return {tool:'office',office:{...officeOpts.value}}
    case 'table': return {tool:'table',table:{...tableOpts.value}}
    case 'qc': return qcParams.value.value?{tool:'qc',qc:qcParams.value.value}:null
    default: return null
  }
})
function applyPreset(p:ConversionPreset){
  if(blocked.value)return
  changeTool(p.tool)
  switch(p.tool){
    case 'process': imageOpts.value={...p.image};break
    case 'ocr': ocrOpts.value={...p.ocr};break
    case 'ofd': ofdOpts.value={...p.ofd};break
    case 'office': officeOpts.value={...p.office};break
    case 'table': tableOpts.value={...p.table};break
    case 'qc': qcOpts.value={...p.qc};break
  }
  toolOptionsOpen.value=true
}
function openScanCompression(){
  if(blocked.value||modalActive.value||reason.value||active.value.id!=='optimize'||!sourceReady.value)return
  scanCompressionEditor.value=selected.value
}
async function convert(){
  if(blocked.value || modalActive.value || reason.value || view.value!=='convert' || !task.value)return
  const id=selected.value, op=active.value.id, count=task.value.Count
  if(op==='pages'||op==='raster'){editor.value=id;return}
  if(op==='page-numbers'){numberEditor.value=id;return}
  if(op==='text-review'){textEditor.value=id;return}
  if(op==='merge'&&mergeStyle.value==='duplex'){duplexEditor.value=id;return}
  if(op==='compare'){comparison.value=id;return}
  const options=presetDraft.value, spec=queueInput(op,options)
  busy.value=true;resetFeedback();progress.value='请选择保存位置…'
  try {
    if(op==='images'){
      progress.value='正在核对图片格式…'
      const problem=await checkImageBatch(count, start=>start===offset.value?Promise.resolve(rows.value):api.Page(id,start), ()=>selected.value===id && task.value?.Count===count)
      if(problem){note.value=problem;return}
      progress.value='请选择保存位置…'
    }
    if(op==='qc'){
      if(options?.tool!=='qc')return
      const r=await api.RunQc(id,options.qc)
      if(!r?.Dir)return
      qcReport.value=r;result.value=r.Message || '已生成质检报告。';resultDir.value=r.Dir
    }else{
      if(!spec)return
      const receipt=await api.CreateBatchTask(id,spec)
      if(!receipt?.ID)return
      result.value='已创建任务「'+receipt.Name+'」。请在任务中心查看实际处理结果。'
      resultDir.value=receipt.OutputDir
      await navigate('tasks',true)
    }
  }catch(e){fail(e);void refreshQueueGate();if(needsOcr.value)void checkOcr();if(needsOffice.value)void checkOffice()}finally{busy.value=false;progress.value=''}
}
async function cancelProcess(){try{await api.CancelProcess();progress.value='正在取消…'}catch(e){fail(e)}}
onMounted(async()=>{
  document.addEventListener('keydown',openShortcut)
  const rt=window.runtime
  if(rt){
    stopStep=rt.EventsOn('pdf-step',s=>{if(busy.value)progress.value=s})
    stopDrop=rt.EventsOn('scan-added',id=>{if(!blocked.value && !modalActive.value)select(id);else void refresh()})
    stopError=rt.EventsOn('scan-error',fail);rt.OnFileDrop(()=>{},false)
  }
  timer=window.setInterval(()=>{
    if(!pageBusy.value && !ordering.value && !pageError.value && tasks.value.some(t=>['running','queued'].includes(t.Status)))void refresh()
    if(Date.now()>=queuePollAt){queuePollAt=Date.now()+1500;void refreshQueueGate()}
  },600)
  queuePollAt=Date.now()+1500;void refreshQueueGate()
  void refresh()
  try{update(await api.Settings())}catch(e){fail(e)}finally{ready.value=true}
})
onUnmounted(()=>{healthAlive=false;++ocrRevision;++officeRevision;document.removeEventListener('keydown',openShortcut);++revision;clearInterval(timer);stopStep?.();stopDrop?.();stopError?.();window.runtime?.OnFileDropOff()})
</script>
<template>
<header class="appbar">
  <div class="brand"><i aria-hidden="true"><ArrowRightLeft :size="20"/></i><b>档通</b><span>DocTrans</span></div>
  <nav class="workspace-nav" aria-label="工作区">
    <button v-for="item in views" :key="item.id" :aria-current="view===item.id?'page':undefined" :disabled="blocked" @click="navigate(item.id)">{{item.title}}</button>
  </nav>
  <button class="theme" :disabled="!ready" :aria-label="pref.Dark?'使用浅色主题':'使用深色主题'" :title="pref.Dark?'浅色主题':'深色主题'" @click="update({Dark:!pref.Dark})"><Sun v-if="pref.Dark"/><Moon v-else/></button>
</header>
<main ref="mainView" class="desk" tabindex="-1" :aria-label="views.find(v=>v.id===view)?.title">
  <div v-if="view==='convert'" class="mode-line">
    <fieldset :disabled="blocked || !ready"><legend>转换模式</legend>
      <label v-for="m in modes" :key="m.id" class="mode" :class="{chosen:pref.Mode===m.id}">
        <input type="radio" name="conversion-mode" :value="m.id" :checked="pref.Mode===m.id" @change="changeMode(m.id)">{{m.title}}
      </label>
    </fieldset><p>{{modeDetail}}</p>
  </div>
  <div v-if="view!=='release'" class="sheet" :class="{quiet:view!=='convert'}">
    <div class="source-head">
      <div class="source-caption"><h1>{{view==='tasks'?'当前索引来源':'源文件'}}</h1>
        <p>{{task ? labels[task.Status]+' · '+task.Count+' 个文件 · '+size(task.Bytes) : '选择或拖入文件、文件夹。每次选择新建一批，不改变原件。'}}</p>
      </div>
      <div class="button-row"><button class="pick" title="选择文件 (Ctrl+O)" aria-keyshortcuts="Control+O" :class="{prominent:!task}" :disabled="blocked" @click="pick(false)"><Plus/>选择文件</button>
        <button title="选择文件夹 (Ctrl+Shift+O)" aria-keyshortcuts="Control+Shift+O" :disabled="blocked" @click="pick(true)"><FolderOpen/>选择文件夹</button></div>
    </div>
    <div v-if="tasks.length" class="batch-bar">
      <label v-if="tasks.length>1">批次 <select aria-label="当前批次" :value="selected" :disabled="blocked" @change="select(Number(($event.target as HTMLSelectElement).value))">
        <option v-for="t in tasks" :key="t.ID" :value="t.ID">{{t.ID}} · {{t.Name}} · {{labels[t.Status]}}</option></select></label>
      <span v-else-if="task" class="batch-name" :title="task.Name">{{task.Name}}</span>
      <span v-if="task && (task.Errors || task.Skipped)">跳过 {{task.Skipped}} · 异常 {{task.Errors}}</span>
      <button v-if="task?.Status==='running'" :disabled="blocked" @click="control('pause')">暂停扫描</button>
      <button v-if="task?.Status==='paused'" :disabled="blocked" @click="control('resume')">继续扫描</button>
      <button v-if="task && ['running','paused','queued'].includes(task.Status)" :disabled="blocked" @click="control('cancel')">取消扫描</button>
      <button v-else-if="task" class="quiet-button" :disabled="blocked" @click="control('remove')" title="从扫描清单移除，不删除原文件">移除批次</button>
    </div>
    <p v-if="task?.Errors" class="notice">最近无法读取：{{task.LastError}}</p>
    <p v-if="pageError" role="status" class="notice">文件清单读取失败：{{pageError}}。重读成功前请勿按旧顺序处理。 <button v-if="view!=='convert'" ref="retryPageButton" :disabled="blocked||pageBusy" @click="rereadPage">重读清单</button></p>
    <div v-if="view==='convert'" class="output-block">
      <div class="tool-choice-row">
      <label class="output-picker">处理方式
        <select ref="toolSelector" :value="manual" :disabled="blocked" @change="changeTool(($event.target as HTMLSelectElement).value as Tool|'')">
          <option value="">{{recommended?'按模式推荐：'+tools.find(t=>t.id===recommended)?.title:'按模式推荐'}}</option>
          <optgroup v-for="group in toolGroups" :key="group" :label="group">
            <option v-for="tool in tools.filter(t=>t.group===group)" :key="tool.id" :value="tool.id">{{tool.title}}</option>
          </optgroup>
        </select>
      </label>
      <ToolFinder :disabled="blocked||editorActive" :selected="hasChoice?active.id:undefined" :recommended="recommended" :batch="task" :rows="rows" @choose="changeTool" @open-change="finderOpen=$event"/>
      </div>
      <p v-if="hasChoice" class="action-detail">{{outputHint}}</p>
      <label v-if="active.id==='merge'&&sourceReady&&task?.Count===2" class="output-picker">合并方式
        <select v-model="mergeStyle" aria-label="合并方式" :disabled="blocked">
          <option value="standard">普通合并（整份接续）</option><option value="duplex">正反面扫描合并（逐页交错）</option>
        </select>
      </label>
      <details v-if="hasChoice && hasOptions" class="options" :open="toolOptionsOpen" @toggle="toolOptionsOpen=($event.target as HTMLDetailsElement).open">
        <summary>调整参数</summary>
<div v-if="active.id==='process'" class="image-opts">
<label>输出格式
<select v-model="imageOpts.Format" :disabled="busy">
<option value="keep">保持原格式</option><option value="jpeg">JPG</option>
<option value="png">PNG</option><option value="tiff">TIFF</option>
</select></label>
<label>JPG 质量<DraftNumber min="1" max="100" v-model="imageOpts.Quality" v-bind="fieldHint('Quality')" :disabled="busy"/></label>
<label>缩放 %<DraftNumber min="10" max="100" v-model="imageOpts.Scale" v-bind="fieldHint('Scale')" :disabled="busy"/></label>
<label>最大宽度<DraftNumber min="0" max="16384" placeholder="不限" v-model="imageOpts.MaxWidth" v-bind="fieldHint('MaxWidth')" :disabled="busy"/></label>
<label>最大高度<DraftNumber min="0" max="16384" placeholder="不限" v-model="imageOpts.MaxHeight" v-bind="fieldHint('MaxHeight')" :disabled="busy"/></label>
<label>DPI
<select v-model.number="imageOpts.DPI" :disabled="busy">
<option :value="0">不修改</option><option :value="150">150</option>
<option :value="200">200</option><option :value="300">300</option><option :value="600">600</option>
</select></label>
<label class="check"><input type="checkbox" v-model="imageOpts.Trim" :disabled="busy">去白边</label>
<label class="check"><input type="checkbox" v-model="imageOpts.Enhance" :disabled="busy">扫描增强</label>
<label class="check"><input type="checkbox" v-model="imageOpts.Gray" :disabled="busy">转灰度</label>
</div>
<div v-if="active.id==='ocr'" class="image-opts">
<label>扫描 DPI
<select v-model.number="ocrOpts.DPI" :disabled="busy">
<option :value="150">150</option><option :value="200">200</option>
<option :value="300">300</option><option :value="600">600</option>
</select></label>
<label class="check"><input type="checkbox" v-model="ocrOpts.Deskew" :disabled="busy">自动纠偏（倾斜明显时）</label>
<span class="hint">{{ocrHint}}</span>
</div>
<div v-if="active.id==='ofd'" class="image-opts">
<label>OFD 类型
<select v-model="ofdOpts.Mode" :disabled="busy">
<option value="double">双层（OCR 文字层）</option><option value="single">单层（仅底图）</option>
</select></label>
<label>扫描 DPI
<select v-model.number="ofdOpts.DPI" :disabled="busy">
<option :value="150">150</option><option :value="200">200</option>
<option :value="300">300</option><option :value="600">600</option>
</select></label>
<label class="check"><input type="checkbox" v-model="ofdOpts.Deskew" :disabled="busy||ofdOpts.Mode==='single'">自动纠偏（倾斜明显时）</label>
<span class="hint">{{ofdOpts.Mode==='double'?(ocrHint):'单层不跑 OCR'}}</span>
</div>
<div v-if="active.id==='office'" class="image-opts">
<label>输出
<select v-model="officeOpts.Output" :disabled="busy">
<option value="pdf">PDF（保留文字层）</option><option value="ofd-single">单层 OFD</option><option value="ofd-double">双层 OFD（OCR 文字层）</option>
</select></label>
<label class="check"><input type="checkbox" v-model="officeOpts.Deskew" :disabled="busy||officeOpts.Output!=='ofd-double'">自动纠偏</label>
<span class="hint">{{officeHint}}</span>
</div>
<div v-if="active.id==='qc'" class="image-opts">
<label>DPI 警告线<DraftNumber min="0" max="2400" v-model="qcOpts.DpiWarn" v-bind="fieldHint('DpiWarn')" :disabled="busy"/></label>
<label>DPI 不合格线<DraftNumber min="0" max="2400" v-model="qcOpts.DpiFail" v-bind="fieldHint('DpiFail')" :disabled="busy"/></label>
<label>空白页 %<DraftNumber min="0" max="100" step="any" v-model="qcOpts.BlankPercent" v-bind="fieldHint('BlankPercent')" :disabled="busy"/></label>
<label>近空白 %<DraftNumber min="0" max="100" step="any" v-model="qcOpts.NearBlankPercent" v-bind="fieldHint('NearBlankPercent')" :disabled="busy"/></label>
<label>模糊警告线<DraftNumber min="0" step="any" v-model="qcOpts.BlurWarn" v-bind="fieldHint('BlurWarn')" :disabled="busy"/></label>
<label>模糊不合格线<DraftNumber min="0" step="any" v-model="qcOpts.BlurFail" v-bind="fieldHint('BlurFail')" :disabled="busy"/></label>
<label>每份逐页上限<DraftNumber min="0" max="10000" v-model="qcOpts.MaxPages" v-bind="fieldHint('MaxPages')" :disabled="busy"/></label>
<span class="hint">质检参数填 0 使用默认值。PDF 按整页可见内容抽样；仅可确认的主扫描图判 DPI/模糊，复杂页面请人工核对。加页码等排版前请先质检原件；仅检查当前文件的可见内容。报告导出 CSV，不改原件。</span>
</div>
<div v-if="active.id==='table'" class="image-opts">
<label>导出格式<select v-model="tableOpts.Format" :disabled="busy">
<option value="xlsx">Excel（每页一个工作表）</option><option value="csv">CSV</option></select></label>
<label class="check"><input type="checkbox" v-model="tableOpts.Deskew" :disabled="busy">自动纠偏（倾斜明显时）</label>
<span class="hint">{{ocrHint}}</span>
</div>
<p v-if="parameterIssue && reason!==parameterIssue.message" id="parameter-hint" class="parameter-hint" role="status">{{parameterIssue.message}}</p>
</details>
      <ConversionPresets :invalid-draft="!!parameterIssue" :draft="presetDraft" :busy="blocked" @apply="applyPreset"/>
      <div class="submit-line">
        <button ref="convertButton" class="primary" :disabled="blocked || !!reason" aria-describedby="process-hint" @click="convert">{{busy?'处理中…':hasChoice?actionText:'开始处理'}}</button>
        <p id="process-hint" role="status">{{reason || (active.id==='text-review'?'只读取已有文字层，按需另存 UTF-8 TXT，不重新识别。':active.id==='compare'?'仅本地只读预览与本段比对，不选择保存位置、不写入原件。':(['pages','raster','page-numbers'].includes(active.id)||(active.id==='merge'&&mergeStyle==='duplex'))?'确认页面后另存，不覆盖原件。':'下一步选择保存位置，可取消；结果写入新文件夹。')}}<template v-if="!reason && needsOcr && ocrStatus?.Ready"> OCR 文件已检查，实际处理时验证引擎。</template></p>
        <button v-if="needsOcr" :disabled="blocked||ocrChecking" @click="checkOcr">重新检查 OCR</button>
        <button v-if="needsOffice" :disabled="blocked||officeChecking" @click="checkOffice">重新检查 Office</button>
        <button v-if="pageError" ref="retryPageButton" :disabled="blocked||pageBusy" @click="rereadPage">重读清单</button>
        <button v-if="busy && active.id==='qc'" @click="cancelProcess">取消质检</button>
        <button v-if="hasChoice&&active.id==='optimize'" ref="scanCompressButton" :disabled="blocked||!!reason||modalActive" @click="openScanCompression">扫描图像压缩（有损）</button>
      </div>
    </div>
  </div>
  <p v-if="(busy && progress) || note" role="status" class="notice">{{(busy && progress)||note}}</p>
  <div v-if="result" role="status" class="receipt">{{result}}<br v-if="resultDir"><span v-if="resultDir">保存位置：{{resultDir}}</span></div>
  <div v-if="qcReport && view==='convert'" class="sheet report">
    <template v-for="f in qcReport.Files" :key="f.Path">
      <div v-if="f.Status!=='PASS'"><b>{{f.Name}} · {{f.Status==='FAIL'?'不合格':'警告'}}</b>
      <span v-for="c in f.Checks.filter(c=>c.Status!=='PASS'||c.Name==='整页检测范围')" :key="c.Name"> {{c.Name}}：{{c.Measured}} {{c.Message}}；</span></div>
    </template>
    <div v-if="qcReport.Total>0 && qcReport.Pass===qcReport.Total"><b>全部通过</b><small>（本次质检阈值与采样范围内）</small></div>
  </div>
  <div v-if="view==='archive'" class="sheet panel"><ArchivePanel :task-id="selected" :task-ready="sourceReady" :busy="busy" @busy="busy=$event"/></div>
  <div v-if="view==='tasks'" class="sheet panel"><TaskPanel :task-id="selected" :task-ready="sourceReady" :queue-accepting="queueAccepting"/></div>
  <div v-if="view==='release'" class="sheet panel"><ReleasePanel @health-checking="runtimeChecking=$event"/><div class="maintenance">
    <span>文件信息缓存</span><button :disabled="blocked" @click="clear">清理缓存</button>
  </div></div>
  <details v-if="view==='convert' && task && task.Count" :key="task.ID" class="sheet files" :open="task.Count<=6">
    <summary>文件清单 <small>{{task.Count}} 个文件</small></summary>
    <p v-if="pageBusy" role="status" class="notice">{{ordering?'正在调整文件顺序…':'正在读取当前页…'}}</p>
    <ol ref="filesElement" :start="offset+1">
      <li v-for="(row,i) in rows" :key="row.Path" :data-file-index="offset+i">
        <span class="index">{{offset+i+1}}</span>
        <details class="file-path"><summary :title="row.Path">{{leaf(row.Path)}}</summary><p>{{row.Path}}</p></details>
        <small class="file-meta">{{row.Kind}} · {{row.Detail}} · {{size(row.Size)}}</small>
        <div v-if="task.Status==='done' && task.Count>1 && ['images','merge','compare'].includes(active.id)" class="shifts">
          <button data-shift="-1" :aria-label="'上移 '+leaf(row.Path)" :disabled="blocked||!sourceReady||offset+i===0" @click="move(offset+i,-1)"><ChevronUp/></button>
          <button data-shift="1" :aria-label="'下移 '+leaf(row.Path)" :disabled="blocked||!sourceReady||offset+i===task.Count-1" @click="move(offset+i,1)"><ChevronDown/></button>
        </div>
      </li>
    </ol>
    <div v-if="task.Count>100" class="pages"><button :disabled="blocked||!!pageError||pageBusy||offset===0" @click="select(selected,offset-100)">上一页</button>
      <span>{{offset/100+1}} / {{Math.ceil(task.Count/100)}}</span>
      <button :disabled="blocked||!!pageError||pageBusy||offset+100>=task.Count" @click="select(selected,offset+100)">下一页</button></div>
  </details>
</main>
<DuplexMerge v-if="duplexEditor" :id="duplexEditor" @close="closeEditor('duplex')"/>
<PageEditor v-if="editor" :id="editor" :images="active.id==='raster'" @close="closeEditor('pages')"/>
<PageNumbersPanel v-if="numberEditor" :id="numberEditor" @close="closeEditor('numbers')"/>
<TextReviewPanel v-if="textEditor" :id="textEditor" @close="closeEditor('text')"/>
<PDFComparison v-if="comparison" :id="comparison" @close="closeEditor('compare')"/>
<ScanCompressionPanel v-if="scanCompressionEditor" :id="scanCompressionEditor" @close="closeEditor('scan-compress')"/>
</template>
<style scoped>
.appbar{display:flex;align-items:center;flex-wrap:wrap;gap:14px;padding:10px clamp(14px,3vw,38px);background:var(--paper);border-bottom:1px solid var(--edge)}
.brand,.workspace-nav,.button-row,.source-head,.batch-bar,.submit-line,.shifts,.pages,.maintenance{display:flex;align-items:center;gap:8px}
.brand{white-space:nowrap}.brand i{width:30px;height:30px;border-radius:8px}.brand b{font-size:17px}.brand span{font-size:12px;color:var(--muted)}
.workspace-nav{flex:1;flex-wrap:wrap}.workspace-nav button,.theme,.button-row button,.submit-line button,.batch-bar button,.pages button,.maintenance button{min-height:36px;padding:5px 12px;border-radius:8px;font-size:14px}
.workspace-nav button{border-color:transparent;background:transparent}.workspace-nav button[aria-current=page]{background:var(--tint);color:var(--red);font-weight:650}
.theme{padding:5px 8px;margin-left:auto}
.desk{display:flex;flex:1;flex-direction:column;align-items:stretch;justify-content:flex-start;place-items:stretch;width:min(100%,1080px);min-width:0;margin:0 auto;padding:clamp(12px,2.2vw,26px) clamp(12px,2vw,24px);gap:14px;outline:none}
.mode-line{display:flex;align-items:center;gap:8px 18px;flex-wrap:wrap}
.mode-line fieldset{display:flex;gap:2px;min-width:0;margin:0;padding:3px;border:1px solid var(--edge);border-radius:10px;background:var(--paper)}
.mode-line legend{position:absolute;width:1px;height:1px;clip-path:inset(50%);overflow:hidden;white-space:nowrap}
.mode{position:relative;border-radius:7px;padding:7px 12px;font-size:14px;cursor:pointer}
.mode.chosen{background:var(--tint);color:var(--red);font-weight:650}.mode input{position:absolute;inline-size:1px;block-size:1px;opacity:0}.mode:has(:focus-visible){outline:2px solid var(--red);outline-offset:1px}
.mode-line p,.source-caption p,.action-detail,.submit-line p,.file-meta,.pages,.batch-bar,.files small{font-size:13px;color:var(--muted);line-height:1.55}
.sheet{min-width:0;border:1px solid var(--edge);border-radius:12px;background:var(--paper);padding:clamp(14px,2vw,22px);box-shadow:0 2px 8px #42253106;text-align:left}
.source-head{justify-content:space-between;flex-wrap:wrap;gap:12px 16px}.source-caption{flex:1 1 200px;min-width:0}.source-caption h1{font-size:16px;margin:0 0 3px}.button-row,.submit-line,.batch-bar,.pages,.maintenance{flex-wrap:wrap}
.prominent{border-color:var(--red);color:var(--red);background:var(--tint);font-weight:650}
.batch-bar:not(:empty){margin-top:8px;min-width:0}.batch-name{max-width:100%;overflow-wrap:anywhere}.batch-bar label{min-width:0;max-width:100%}.batch-bar select{max-width:min(100%,340px)}
.batch-bar button{min-height:30px;font-size:12px}.quiet-button{margin-left:auto;border-color:transparent;color:var(--muted)}
.output-block{border-top:1px solid var(--edge);margin-top:16px;padding-top:12px}
.tool-choice-row{display:flex;gap:8px;align-items:center;flex-wrap:wrap;min-width:0}.tool-choice-row .output-picker{min-width:0;max-width:100%}
.output-picker{display:flex;gap:10px;align-items:center;flex-wrap:wrap;font-size:13px;font-weight:650}
.output-picker select,.batch-bar select,.image-opts select,.image-opts input[type=number]{border:1px solid var(--edge);border-radius:7px;min-height:34px;padding:4px 8px;color:var(--ink);background:var(--paper);max-width:100%;font:inherit}
.output-picker select{min-width:min(190px,100%)}.action-detail{margin-top:5px}.submit-line{margin-top:12px}.submit-line p{flex:1 1 190px;overflow-wrap:anywhere}.submit-line .primary{min-width:108px}
.options{margin-top:8px;font-size:13px}.options>summary,.file-path>summary,.files>summary{cursor:pointer}.options>summary{padding:3px 0;width:fit-content;color:var(--muted)}
.image-opts{display:flex;flex-wrap:wrap;gap:10px 14px;align-items:end;padding:10px 0}.image-opts label{display:flex;flex-direction:column;gap:3px;color:var(--muted);max-width:100%}
.image-opts input[type=number]{width:100px}.desk :deep(label.check){position:static}.image-opts label.check{flex-direction:row;align-items:center;gap:6px;min-height:34px;color:var(--ink)}.image-opts .hint{margin:0;align-self:center}
.image-opts input[aria-invalid=true]{border-color:var(--red)}.parameter-hint{font-size:13px;color:var(--red)}
button:disabled{opacity:.52;cursor:default}button:focus-visible,select:focus-visible,summary:focus-visible,input:focus-visible{outline:2px solid var(--red);outline-offset:2px}
.notice,.receipt,.report{font-size:13px;line-height:1.5;overflow-wrap:anywhere;user-select:text}.desk [role=status]{margin:0}.receipt{border:1px solid var(--edge);background:var(--tint);border-radius:8px;padding:10px 12px}.receipt span{color:var(--muted)}.report>div+div{margin-top:6px}
.files{padding-block:12px}.files>summary{font-size:14px;font-weight:650}.files small{font-weight:400}.files ol{margin:8px 0 0;padding:0;list-style:none}.files li{display:grid;grid-template-columns:2.3em minmax(0,1fr) auto auto;align-items:start;gap:5px 9px;border-top:1px solid var(--edge);padding:7px 0;font-size:13px;line-height:1.6}.file-path{min-width:0}.file-path summary,.file-path p{overflow-wrap:anywhere}.file-path p{color:var(--muted);user-select:text;padding:4px 0}
.index{color:var(--muted);font-variant-numeric:tabular-nums}.shifts{gap:4px}.shifts button{min-height:27px;min-width:28px;padding:0 2px;border-radius:5px}.shifts button svg{width:16px}.pages{justify-content:flex-end;margin:8px 0 0}
.maintenance{justify-content:space-between;margin-top:14px;padding-top:12px;border-top:1px solid var(--edge);font-size:13px}.panel{overflow-wrap:anywhere}.desk .quiet .source-caption h1{font-size:14px}
@media(max-width:680px){.appbar{gap:7px 12px}.workspace-nav{order:3;flex-basis:100%;gap:4px}.workspace-nav button{padding:4px 9px}.brand span{display:inline}.mode-line{gap:6px}.mode-line p{flex-basis:100%}.files li{grid-template-columns:2em minmax(0,1fr) auto}.files .file-meta{grid-column:2;grid-row:2}.files .shifts{grid-column:3;grid-row:1 / span 2}.button-row{flex-wrap:wrap}.desk{gap:10px}}
@media(max-width:390px){.mode{padding-inline:8px}.submit-line p{flex-basis:100%}}
@media(forced-colors:active){.mode.chosen,.workspace-nav button[aria-current=page]{outline:2px solid Highlight}}
</style>
