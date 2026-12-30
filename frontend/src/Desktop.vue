<script setup lang="ts">
import {defineAsyncComponent,computed,ref,onMounted,onUnmounted} from 'vue'
import {FolderOpen,Plus,Check,Moon,Sun,ArrowRightLeft,Layers,FileImage,Images,Combine,Scissors,Minimize2,ChevronUp,ChevronDown,SlidersHorizontal,ScanText,FileArchive,FileSpreadsheet,ClipboardCheck,Archive,Table,ListTodo,KeyRound} from 'lucide-vue-next'
import {desktop,type Task,type Row,type Settings,type ImageOptions,type OcrOptions,type OcrStatus,type OfdOptions,type OfficeOptions,type OfficeStatus,type QcOptions,type QcReport,type TableOptions,type BatchSpec} from './bridge'
import ArchivePanel from './ArchivePanel.vue'
import TaskPanel from './TaskPanel.vue'
import ReleasePanel from './ReleasePanel.vue'
const api=desktop!
const PageEditor=defineAsyncComponent(()=>import('./PageEditor.vue'))
const editor=ref(0)
const tools=[
 {id:'pages',icon:Layers,title:'页面管理',desc:'排序、旋转、提取和删除'},
 {id:'images',icon:Images,title:'图片转 PDF',desc:'JPG、PNG 合成一份文档'},
 {id:'raster',icon:FileImage,title:'PDF 转图片',desc:'逐页导出 PNG、JPG'},
 {id:'merge',icon:Combine,title:'合并 PDF',desc:'按列表顺序合并多份 PDF'},
 {id:'split',icon:Scissors,title:'拆分 PDF',desc:'将一份 PDF 逐页保存'},
 {id:'optimize',icon:Minimize2,title:'压缩 PDF',desc:'优化结构，保留原图质量'},
 {id:'process',icon:SlidersHorizontal,title:'图片处理',desc:'批量压缩、转换、增强扫描件'},
 {id:'ocr',icon:ScanText,title:'OCR 双层 PDF',desc:'图片/PDF 识别生成可搜索 PDF'},
 {id:'ofd',icon:FileArchive,title:'OFD 输出',desc:'图片/PDF 生成单层或双层 OFD'},
 {id:'office',icon:FileSpreadsheet,title:'Office 转换',desc:'Word/Excel/PPT 转 PDF 或 OFD'},
 {id:'qc',icon:ClipboardCheck,title:'转换前质检',desc:'DPI、空白页、模糊检测报告'},
 {id:'archive',icon:Archive,title:'档案著录',desc:'元数据模板、批量著录、档号规则'},
 {id:'table',icon:Table,title:'表格识别',desc:'OCR 表格转 Excel/CSV'},
 {id:'tasks',icon:ListTodo,title:'任务中心',desc:'任务续跑、文件夹监控、全文检索'},
 {id:'release',icon:KeyRound,title:'授权与更新',desc:'授权激活、检查更新、旧版迁移'}
]
const active=ref(tools[1]), busy=ref(false), progress=ref(''), result=ref('')
const ocrOpts=ref<OcrOptions>({DPI:300,Deskew:true})
const ocrStatus=ref<OcrStatus|null>(null)
const ofdOpts=ref<OfdOptions>({Mode:'double',DPI:300,Deskew:true})
const officeOpts=ref<OfficeOptions>({Output:'pdf',Deskew:true})
const officeStatus=ref<OfficeStatus|null>(null)
const qcOpts=ref<QcOptions>({DpiWarn:200,DpiFail:150,BlankPercent:0.1,NearBlankPercent:1,BlurWarn:500,BlurFail:100,MaxPages:100})
const qcReport=ref<QcReport|null>(null)
const tableOpts=ref<TableOptions>({Format:'xlsx',Deskew:true})
const imageOpts=ref<ImageOptions>({Format:'keep',Quality:92,Scale:100,MaxWidth:0,MaxHeight:0,DPI:0,Gray:false,Trim:false,Enhance:false})
const reason=computed(()=>{
 const t=task.value
 if(!t||t.Status!=='done'||!t.Count)return '请先完成文件扫描'
 if(active.value.id==='images')return t.ByKind['图片']===t.Count?'':'请单独添加 JPG 或 PNG'
 if(active.value.id==='process')return t.ByKind['图片']===t.Count?'':'请单独添加图片（JPG、PNG、BMP、TIFF）'
 if(active.value.id==='ocr'){
   if(ocrStatus.value&&!ocrStatus.value.Ready)return ocrStatus.value.Message
   return (t.ByKind['图片']||0)+(t.ByKind.PDF||0)===t.Count?'':'请添加图片或 PDF'
 }
 if(active.value.id==='ofd'){
   if(ofdOpts.value.Mode==='double'&&ocrStatus.value&&!ocrStatus.value.Ready)return ocrStatus.value.Message
   return (t.ByKind['图片']||0)+(t.ByKind.PDF||0)===t.Count?'':'请添加图片或 PDF'
 }
 if(active.value.id==='office'){
   if(officeStatus.value&&!officeStatus.value.Ready)return officeStatus.value.Message
   if(officeOpts.value.Output==='ofd-double'&&ocrStatus.value&&!ocrStatus.value.Ready)return ocrStatus.value.Message
   return t.ByKind.Office===t.Count?'':'请单独添加 Office 文档'
 }
 if(active.value.id==='archive'||active.value.id==='tasks'||active.value.id==='release')return ''
 if(active.value.id==='qc')return (t.ByKind['图片']||0)+(t.ByKind.PDF||0)===t.Count?'':'请添加图片或 PDF'
 if(active.value.id==='table'){
   if(ocrStatus.value&&!ocrStatus.value.Ready)return ocrStatus.value.Message
   return (t.ByKind['图片']||0)+(t.ByKind.PDF||0)===t.Count?'':'请添加图片或 PDF'
 }
 if(t.ByKind.PDF!==t.Count)return '请单独添加 PDF'
 return active.value.id==='merge'?(t.Count<2?'请添加至少两个 PDF':''):(t.Count!==1?'请单独添加一个 PDF':'')
})
function batchSpec():BatchSpec{
 const id=active.value.id
 return {Op:['images','merge','split','optimize'].includes(id)?'convert':id,
  ConvertOp:id,Image:{...imageOpts.value},Ocr:{...ocrOpts.value},
  Ofd:{...ofdOpts.value},Office:{...officeOpts.value},Table:{...tableOpts.value}}
}
async function convert(){
 if(busy.value||reason.value)return
 if(['pages','raster'].includes(active.value.id)){editor.value=selected.value;return}
 if(active.value.id==='qc'){
  busy.value=true;progress.value='请选择保存位置';note.value='';result.value='';qcReport.value=null
  try{
   const r=await api.RunQc(selected.value,{...qcOpts.value})
   qcReport.value=r;result.value=r.Message+' · 报告：'+r.Dir
  }catch(e){fail(e)}finally{busy.value=false;progress.value=''}
  return
 }
 // Batch conversions run as persistent tasks (pause/resume/retry in
 // the task center, survive restarts).
 busy.value=true;progress.value='请选择保存位置';note.value='';result.value='';qcReport.value=null
 try{
  const task=await api.CreateBatchTask(selected.value,batchSpec())
  if(!task.ID)return
  result.value='已创建任务「'+task.Name+'」，可在任务中心暂停、继续、重试失败文件'
  active.value=tools.find(t=>t.id==='tasks')!
 }catch(e){fail(e)}finally{busy.value=false;progress.value=''}
}
async function cancelProcess(){try{await api.CancelProcess();progress.value='正在取消…'}catch(e){fail(e)}}
async function move(index:number,delta:number){
 const id=selected.value
 try{await api.Move(id,index,delta);if(id===selected.value)select(id,Math.floor((index+delta)/100)*100)}catch(e){fail(e)}
}
let stopStep:()=>void
const labels={queued:'等待中',running:'扫描中',paused:'已暂停',done:'扫描结束',cancelled:'已取消'}
const pref=ref<Settings>({Mode:'quick',Dark:false})
const tasks=ref<Task[]>([]), rows=ref<Row[]>([])
const selected=ref(0),offset=ref(0),note=ref(''),ready=ref(false)
const task=computed(()=>tasks.value.find(x=>x.ID===selected.value))
const size=(bytes:number)=>bytes<1048576?Math.ceil(bytes/1024)+' KB':(bytes/1048576).toFixed(1)+' MB'
let revision=0, timer:number, stopDrop:()=>void, stopError:()=>void
let pageKey=''
function fail(e:unknown){note.value=String(e)}
async function refresh(){
 const n=++revision
 try{
  const data=await api.Tasks()
  if(n!==revision)return
  tasks.value=data
  if(!task.value){selected.value=data.at(-1)?.ID||0;offset.value=0}
  const t=task.value
  if(!t){rows.value=[];pageKey='';return}
  const key=[t.ID,offset.value,Math.min(t.Count,offset.value+100)].join('/')
  if(key===pageKey)return
  const page=await api.Page(t.ID,offset.value)
  if(n===revision){rows.value=page;pageKey=key}
 }catch(e){fail(e)}
}
function select(id:number,start=0){if(!id)return;selected.value=id;offset.value=start;rows.value=[];pageKey='';note.value='';refresh()}
async function pick(folder:boolean){try{select(await api.Pick(folder))}catch(e){fail(e)}}
async function control(action:string){
 try{await api.Control(selected.value,action);note.value=''}catch(e){fail(e)}
 await refresh()
}
async function clear(){try{await api.ClearCache();note.value='已清空文件信息缓存，原文件和记录保留'}catch(e){fail(e)}}
let saving=Promise.resolve()
function update(change:Partial<Settings>){
 const value={...pref.value,...change}
 pref.value=value
 document.documentElement.dataset.theme=value.Dark?'dark':'light'
 if(ready.value)saving=saving.then(()=>api.Save(value)).catch(fail)
}
onMounted(async()=>{
 const rt=window.runtime
 if(rt){
   stopStep=rt.EventsOn('pdf-step',s=>progress.value=s)
   stopDrop=rt.EventsOn('scan-added',id=>select(id))
   stopError=rt.EventsOn('scan-error',fail)
   rt.OnFileDrop(()=>{},false)
 }
 timer=window.setInterval(()=>{if(tasks.value.some(t=>['running','queued'].includes(t.Status)))refresh()},500)
 try{update(await api.Settings());ready.value=true}catch(e){fail(e)}
 try{ocrStatus.value=await api.OcrStatus()}catch(e){fail(e)}
 try{officeStatus.value=await api.OfficeStatus()}catch(e){fail(e)}
 await refresh()
})
onUnmounted(()=>{clearInterval(timer);stopStep?.();stopDrop?.();stopError?.();window.runtime?.OnFileDropOff()})
</script>
<template>
<header><strong><i><ArrowRightLeft/></i>档通 <small>DocTrans</small></strong>
<button @click="clear">清理缓存</button>
<button class="icon" aria-label="切换主题" @click="update({Dark:!pref.Dark})"><Sun v-if="pref.Dark"/><Moon v-else/></button>
</header>
<main class="native"><section>
<div class="tab">PDF 工具</div>
<div class="paper">
<div class="covers" :class="{compact:task}">
<button v-for="m in tools" :disabled="busy" :key="m.title" @click="active=m" :aria-pressed="active.id===m.id">
<Check v-if="active.id===m.id" class="check" :size="16"/>
<component :is="m.icon" class="art" :size="task?22:36"/><b>{{m.title}}</b><span v-if="!task">{{m.desc}}</span>
</button>
</div>
<div class="actions">
<button class="primary" @click="pick(false)"><Plus/>选择文件</button>
<button @click="pick(true)"><FolderOpen/>选择文件夹</button>
</div>
<p class="hint">可拖入文件或文件夹 · 每批单独处理，原文件不变</p>
<p role="status" class="path">{{busy?progress:note}}</p>
<p v-if="result" class="path result">{{result}}</p>
<div v-if="active.id==='process'" class="image-opts">
<label>输出格式
<select v-model="imageOpts.Format" :disabled="busy">
<option value="keep">保持原格式</option><option value="jpeg">JPG</option>
<option value="png">PNG</option><option value="tiff">TIFF</option>
</select></label>
<label>JPG 质量<input type="number" min="1" max="100" v-model.number="imageOpts.Quality" :disabled="busy"></label>
<label>缩放 %<input type="number" min="10" max="100" step="5" v-model.number="imageOpts.Scale" :disabled="busy"></label>
<label>最大宽度<input type="number" min="0" max="16384" placeholder="不限" v-model.number="imageOpts.MaxWidth" :disabled="busy"></label>
<label>最大高度<input type="number" min="0" max="16384" placeholder="不限" v-model.number="imageOpts.MaxHeight" :disabled="busy"></label>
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
<span class="hint">{{ocrStatus?ocrStatus.Message:'正在检查 OCR 组件…'}}</span>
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
<span class="hint">{{ofdOpts.Mode==='double'?(ocrStatus?ocrStatus.Message:'正在检查 OCR 组件…'):'单层不跑 OCR'}}</span>
</div>
<div v-if="active.id==='office'" class="image-opts">
<label>输出
<select v-model="officeOpts.Output" :disabled="busy">
<option value="pdf">PDF（保留文字层）</option><option value="ofd-single">单层 OFD</option><option value="ofd-double">双层 OFD（OCR 文字层）</option>
</select></label>
<label class="check"><input type="checkbox" v-model="officeOpts.Deskew" :disabled="busy||officeOpts.Output!=='ofd-double'">自动纠偏</label>
<span class="hint">{{officeStatus?officeStatus.Message:'正在检查 LibreOffice…'}}</span>
</div>
<div v-if="active.id==='qc'" class="image-opts">
<label>DPI 警告线<input type="number" min="1" v-model.number="qcOpts.DpiWarn" :disabled="busy"></label>
<label>DPI 不合格线<input type="number" min="1" v-model.number="qcOpts.DpiFail" :disabled="busy"></label>
<label>空白页 %<input type="number" min="0" step="0.1" v-model.number="qcOpts.BlankPercent" :disabled="busy"></label>
<label>近空白 %<input type="number" min="0" step="0.1" v-model.number="qcOpts.NearBlankPercent" :disabled="busy"></label>
<label>模糊警告线<input type="number" min="0" v-model.number="qcOpts.BlurWarn" :disabled="busy"></label>
<label>模糊不合格线<input type="number" min="0" v-model.number="qcOpts.BlurFail" :disabled="busy"></label>
<span class="hint">低于阈值判警告/不合格；报告导出为 CSV，原文件不变</span>
</div>
<div v-if="active.id==='table'" class="image-opts">
<label>导出格式<select v-model="tableOpts.Format" :disabled="busy">
<option value="xlsx">Excel（每页一个工作表）</option><option value="csv">CSV</option></select></label>
<label class="check"><input type="checkbox" v-model="tableOpts.Deskew" :disabled="busy">自动纠偏（倾斜明显时）</label>
<span class="hint">{{ocrStatus?ocrStatus.Message:'正在检查 OCR 组件…'}}</span>
</div>
<ArchivePanel v-if="active.id==='archive'" :task-id="selected" :task-ready="!!task&&task.Status==='done'&&task.Count>0" :busy="busy" @busy="busy=$event"/>
<TaskPanel v-if="active.id==='tasks'" :task-id="selected" :task-ready="!!task&&task.Status==='done'&&task.Count>0"/>
<ReleasePanel v-if="active.id==='release'"/>
<div v-if="qcReport" class="report">
<template v-for="f in qcReport.Files" :key="f.Path">
<div v-if="f.Status!=='PASS'"><b>{{f.Name}} · {{f.Status==='FAIL'?'不合格':'警告'}}</b>
<span v-for="c in f.Checks.filter(c=>c.Status!=='PASS')" :key="c.Name"> {{c.Name}}：{{c.Measured}} {{c.Message}}；</span></div>
</template>
<div v-if="qcReport.Pass===qcReport.Total">全部通过</div>
</div>
<template v-if="task">
<nav><button v-for="t in tasks" :key="t.ID" :aria-pressed="t.ID===selected" @click="select(t.ID)" :title="t.Name">{{t.ID}} · {{labels[t.Status]}} · {{t.Name}}</button></nav>
<div class="summary">
<b>{{task.Count}} 个文件 · {{size(task.Bytes)}}</b>
<span v-for="(count,kind) in task.ByKind" :key="kind">{{kind}} {{count}}</span>
<span>跳过 {{task.Skipped}} · 异常 {{task.Errors}} · 缓存命中 {{task.Hits}}</span>
</div>
<p v-if="task.Errors" class="path">最近无法读取 {{task.LastError}}</p>
<div class="list">
<div v-for="(row,i) in rows" :key="row.Path"><template v-if="task.Status==='done' && task.Count>1 && ['images','merge'].includes(active.id)">
<button class="shift" aria-label="上移" :disabled="busy||offset+i===0" @click="move(offset+i,-1)"><ChevronUp/></button>
<button class="shift" aria-label="下移" :disabled="busy||offset+i===task.Count-1" @click="move(offset+i,1)"><ChevronDown/></button>
</template><small>{{offset+i+1}} · {{row.Kind}}</small><span :title="row.Path">{{row.Path}}</span>{{row.Detail}} · {{size(row.Size)}}</div>
</div>
<div class="actions">
<button v-if="offset" @click="select(selected,offset-100)">上一页</button>
<span v-if="task.Count>100">{{offset/100+1}} / {{Math.ceil(task.Count/100)}}</span>
<button v-if="offset+100<task.Count" @click="select(selected,offset+100)">下一页</button>
<button v-if="task.Status==='running'" @click="control('pause')">暂停</button>
<button v-if="task.Status==='paused'" @click="control('resume')">继续</button>
<button v-if="['running','paused','queued'].includes(task.Status)" @click="control('cancel')">取消任务</button>
<button v-else :disabled="busy" @click="control('remove')">移除记录</button>
<template v-if="task.Status==='done'">
<span v-if="active.id==='archive'" class="hint">在上方档案著录面板操作</span>
<span v-else-if="active.id==='tasks'" class="hint">在上方任务中心面板操作</span>
<span v-else-if="active.id==='release'" class="hint">在上方授权与更新面板操作</span>
<span v-else-if="reason" class="hint">{{reason}}</span>
<button v-else class="primary" :disabled="busy" @click="convert">{{busy?'处理中…':active.id==='pages'?'管理页面':active.id==='raster'?'选择导出页面':'开始'+active.title}}</button>
<button v-if="busy&&active.id==='qc'" @click="cancelProcess">取消处理</button>
</template>
</div>
</template>
</div>
</section></main>
<PageEditor v-if="editor" :id="editor" :images="active.id==='raster'" @close="editor=0"/>
<footer>档通 DocTrans · 本地处理 · 输出至新文件夹</footer>
</template>
<style scoped>
.native{grid-template-columns:minmax(0,1fr)}
section{width:min(100%,1040px);padding:4px 0 0;border-radius:0 16px 16px}
.paper{border-radius:0 16px 16px;padding:28px}
.covers{max-width:none;grid-template-columns:repeat(3,minmax(0,1fr))}
.covers button{align-items:center;border-radius:14px;padding:24px 6px;font-size:13px}
.art{color:var(--red)}
.covers.compact{grid-template-columns:repeat(5,minmax(0,1fr));gap:7px}.compact button{flex-direction:row;padding:8px}
.compact .art{margin:0}
.compact .check{display:none}
.shift{min-height:28px;padding:0 4px}
button:disabled{opacity:.45;cursor:default}
.image-opts{display:flex;flex-wrap:wrap;gap:12px;align-items:end;margin-top:16px;font-size:13px}
.image-opts label{display:flex;flex-direction:column;gap:4px;color:var(--muted)}
.image-opts label.check{flex-direction:row;align-items:center;color:var(--ink);padding-bottom:8px}
.image-opts input[type=number],.image-opts select{min-height:36px;padding:0 8px;border:1px solid var(--border,#ccc);border-radius:8px;background:transparent;color:var(--ink);width:96px}
.report{margin-top:14px;font-size:13px;max-height:34vh;overflow:auto;text-align:left}
.preview{border-collapse:collapse;margin:6px 0 12px}
.preview td{border:1px solid var(--border,#ccc);padding:3px 8px;white-space:nowrap}
.result{padding:10px;background:var(--tint);border-radius:10px;user-select:text;color:var(--ink)}
@media(max-width:1040px){.covers{gap:9px}.covers b{font-size:16px}.covers span{display:none}.compact .art{display:none}.covers .check{right:4px;top:4px}}
.compact b{font-size:14px;white-space:nowrap}
nav,.summary{display:flex;gap:10px;align-items:center;margin-top:16px;font-size:13px}
nav{overflow:auto;padding-bottom:6px}
nav button{display:block;flex:none;max-width:210px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;min-height:36px}
nav button[aria-pressed=true]{color:var(--red);background:var(--tint)}
.summary{flex-wrap:wrap}
.summary span:last-child{margin-left:auto;color:var(--muted)}
.list{font-size:13px;max-height:30vh;margin:12px 0}
.list span,.path{overflow-wrap:anywhere}
.list small{color:var(--red);font-size:12px}
</style>
