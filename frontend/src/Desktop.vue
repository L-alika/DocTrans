<script setup lang="ts">
import {computed,ref,onMounted,onUnmounted} from 'vue'
import {FolderOpen,Plus,Check,Moon,Sun,ArrowRightLeft} from 'lucide-vue-next'
import {desktop,presets,type Task,type Row,type Settings} from './bridge'
import quick from './quick.svg'
import hd from './hd.svg'
import archive from './archive.svg'
const api=desktop!
const modes=[
 {image:quick,title:'快速转换',desc:'直接生成 PDF，跳过文字识别'},
 {image:hd,title:'高清转换',desc:'扫描件识别为可搜索 PDF'},
 {image:archive,title:'档案专业',desc:'归档与质量检查'}
]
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
   stopDrop=rt.EventsOn('scan-added',id=>select(id))
   stopError=rt.EventsOn('scan-error',fail)
   rt.OnFileDrop(()=>{},false)
 }
 timer=window.setInterval(()=>{if(tasks.value.some(t=>['running','queued'].includes(t.Status)))refresh()},500)
 try{update(await api.Settings());ready.value=true}catch(e){fail(e)}
 await refresh()
})
onUnmounted(()=>{clearInterval(timer);stopDrop?.();stopError?.();window.runtime?.OnFileDropOff()})
</script>
<template>
<header><strong><i><ArrowRightLeft/></i>档通 <small>DocTrans</small></strong>
<button @click="clear">清理缓存</button>
<button class="icon" aria-label="切换主题" @click="update({Dark:!pref.Dark})"><Sun v-if="pref.Dark"/><Moon v-else/></button>
</header>
<main class="native"><section>
<div class="tab">文件预检</div>
<div class="paper">
<div class="covers" :class="{compact:task}">
<button v-for="(m,i) in modes" :key="m.title" @click="update({Mode:presets[i]})" :aria-pressed="pref.Mode===presets[i]">
<Check v-if="pref.Mode===presets[i]" class="check" :size="16"/>
<img :src="m.image" alt=""/><b>{{m.title}}</b><span v-if="!task">{{m.desc}}</span>
</button>
</div>
<div class="actions">
<button class="primary" @click="pick(false)"><Plus/>选择文件</button>
<button @click="pick(true)"><FolderOpen/>选择文件夹</button>
</div>
<p class="hint">支持拖入文件或目录 · 当前仅扫描和统计，转换模式只保存偏好</p>
<p role="status">{{note}}</p>
<template v-if="task">
<nav><button v-for="t in tasks" :key="t.ID" :aria-pressed="t.ID===selected" @click="select(t.ID)" :title="t.Name">{{t.ID}} · {{labels[t.Status]}} · {{t.Name}}</button></nav>
<div class="summary">
<b>{{task.Count}} 个文件 · {{size(task.Bytes)}}</b>
<span v-for="(count,kind) in task.ByKind" :key="kind">{{kind}} {{count}}</span>
<span>跳过 {{task.Skipped}} · 异常 {{task.Errors}} · 缓存命中 {{task.Hits}}</span>
</div>
<p v-if="task.Errors" class="path">最近无法读取 {{task.LastError}}</p>
<div class="list">
<div v-for="row in rows" :key="row.Path"><small>{{row.Kind}}</small><span :title="row.Path">{{row.Path}}</span>{{row.Detail}} · {{size(row.Size)}}</div>
</div>
<div class="actions">
<button v-if="offset" @click="select(selected,offset-100)">上一页</button>
<span v-if="task.Count>100">{{offset/100+1}} / {{Math.ceil(task.Count/100)}}</span>
<button v-if="offset+100<task.Count" @click="select(selected,offset+100)">下一页</button>
<button v-if="task.Status==='running'" @click="control('pause')">暂停</button>
<button v-if="task.Status==='paused'" @click="control('resume')">继续</button>
<button v-if="['running','paused','queued'].includes(task.Status)" @click="control('cancel')">取消任务</button>
<button v-else @click="control('remove')">移除记录</button>
</div>
</template>
</div>
</section></main>
<footer>Go 桌面测试版 · 文件仅在本机读取</footer>
</template>
<style scoped>
.native{grid-template-columns:minmax(0,1fr)}
section{width:min(100%,1040px);padding:4px 0 0;border-radius:0 16px 16px}
.paper{border-radius:0 16px 16px;padding:28px}
.covers{max-width:none;grid-template-columns:repeat(3,minmax(0,1fr))}
.covers button{align-items:center;border-radius:14px;padding:24px 6px;font-size:13px}
.covers img{width:100%;height:clamp(96px,16vh,155px)}
.compact button{flex-direction:row;padding:8px}
.compact img{width:60px;height:50px}
.compact b{font-size:15px}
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
