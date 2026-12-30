<script setup lang="ts">
import {computed,ref,onMounted,onBeforeUnmount,shallowRef} from 'vue'
import {RotateCw,Trash2,Undo2,X,ChevronLeft,ChevronRight} from 'lucide-vue-next'
import {getDocument,GlobalWorkerOptions,type PDFDocumentProxy,type PDFDocumentLoadingTask} from 'pdfjs-dist'
import worker from 'pdfjs-dist/build/pdf.worker.min.mjs?url'
import Thumbnail from './Thumbnail.vue'
import {desktop} from './bridge'

GlobalWorkerOptions.workerSrc=worker
const props=defineProps<{id:number}>()
const emit=defineEmits<{close:[]}>()
type Item={Page:number;Turn:number}
const dialog=ref<HTMLDialogElement>()
const doc=shallowRef<PDFDocumentProxy>()
const pages=ref<Item[]>([]), selected=ref<number[]>([]), offset=ref(0)
const history=ref<Item[][]>([])
const limit=12, visible=computed(()=>pages.value.slice(offset.value,offset.value+limit))
const message=ref('正在读取 PDF…'),busy=ref(false),drag=ref(0),range=ref('')
const request=new AbortController()
let loading:PDFDocumentLoadingTask|undefined,version='',closed=false
onMounted(async()=>{
 dialog.value?.showModal()
 try{
  const r=await fetch('./preview/'+props.id,{signal:request.signal,cache:'no-store'})
  if(!r.ok)throw new Error(await r.text())
  version=r.headers.get('X-Document')||''
  if(!version)throw new Error('无法确认文档版本，请重新选择文件')
  const data=await r.arrayBuffer()
  if(closed)return
  loading=getDocument({data,isEvalSupported:false,cMapUrl:new URL('./cmaps/',location.href).href,cMapPacked:true,standardFontDataUrl:new URL('./standard_fonts/',location.href).href})
  doc.value=await loading.promise
  pages.value=Array.from({length:doc.value.numPages},(_,i)=>({Page:i+1,Turn:0}))
  message.value=''
 }catch(e){message.value='无法预览，'+String(e)}
})
onBeforeUnmount(()=>{closed=true;request.abort();void loading?.destroy()})
function saveStep(){
 history.value.push(pages.value.map(p=>({...p})))
 if(history.value.length>20)history.value.shift()
 message.value=''
}
function undo(){
 const last=history.value.pop()
 if(last){pages.value=last;selected.value=[];message.value=''}
}
function rotate(){
 saveStep()
 const ids=new Set(selected.value)
 for(const p of pages.value)if(ids.has(p.Page))p.Turn=(p.Turn+90)%360
}
function remove(){
 const ids=new Set(selected.value)
 if(!ids.size||ids.size===pages.value.length)return
 saveStep()
 pages.value=pages.value.filter(p=>!ids.has(p.Page))
 selected.value=[]
 offset.value=Math.min(offset.value,Math.floor((pages.value.length-1)/limit)*limit)
}
function move(from:number,to:number){
 if(busy.value||from===to||from<0||to<0||to>=pages.value.length)return
 saveStep()
 pages.value.splice(to,0,pages.value.splice(from,1)[0])
 offset.value=Math.floor(to/limit)*limit
}
function drop(to:number){
 if(drag.value)move(pages.value.findIndex(p=>p.Page===drag.value),to)
 drag.value=0
}
function choose(){
 const ids=new Set<number>(), valid=new Set(pages.value.map(p=>p.Page))
 for(const part of range.value.split(/[,，]/)){
  const m=part.trim().match(/^(\d+)(?:\s*-\s*(\d+))?$/)
  if(!m||!valid.has(+m[1])||+(m[2]||m[1])<+m[1]||!valid.has(+(m[2]||m[1]))){message.value='请填写仍在列表中的原页码，例如 1,3-5';return}
  for(let i=+m[1];i<=+(m[2]||m[1]);i++){
   if(!valid.has(i)){message.value='范围包含已删除的页面';return}
   ids.add(i)
  }
 }
 selected.value=[...ids];message.value=''
}
async function output(only:boolean){
 const ids=new Set(selected.value)
 const edits=pages.value.filter(p=>!only||ids.has(p.Page)).map(p=>({...p}))
 if(!edits.length||busy.value)return
 busy.value=true;message.value='请选择保存位置，导出期间请勿关闭窗口'
 try{
  const r=await desktop!.ExportPages(props.id,version,edits)
  message.value=r.Dir?'已保存 '+r.Pages+' 页 · '+r.Dir+'\\pages.pdf':'已取消保存'
 }catch(e){message.value=String(e)}finally{busy.value=false}
}
</script>
<template>
<dialog ref="dialog" aria-label="页面管理" @cancel.prevent="!busy&&emit('close')">
 <div class="bar"><b>页面管理</b><span>共 {{pages.length}} 页 · 已选 {{selected.length}} 页</span>
 <button class="end" :disabled="busy" aria-label="关闭页面管理" @click="emit('close')"><X/></button></div>
 <fieldset :disabled="busy||!pages.length">
 <div class="bar">
 <input v-model="range" aria-label="原页码" placeholder="原页码 1,3-5" @keydown.enter="choose"/>
 <button @click="choose">选中</button>
 <button @click="selected=selected.length?[]:pages.map(p=>p.Page)">{{selected.length?'清空选择':'全选'}}</button>
 <button :disabled="!selected.length" @click="rotate"><RotateCw/>旋转</button>
 <button :disabled="!selected.length||selected.length===pages.length" @click="remove"><Trash2/>删除</button>
 <button :disabled="!history.length" @click="undo"><Undo2/>撤销</button>
 </div>
 <div class="grid" v-if="doc">
 <article v-for="(p,i) in visible" :key="p.Page" :class="{chosen:selected.includes(p.Page)}"
 :draggable="!busy" @dragstart="drag=p.Page;$event.dataTransfer?.setData('text/plain',String(p.Page))" @dragover.prevent @drop.prevent="drop(offset+i)" @dragend="drag=0">
 <label><input type="checkbox" v-model="selected" :value="p.Page" :aria-label="'原第 '+p.Page+' 页'"/>
 <Thumbnail :doc="doc" :page="p.Page" :turn="p.Turn"/></label>
 <div class="bar">
 <button :disabled="offset+i===0" aria-label="前移" @click="move(offset+i,offset+i-1)"><ChevronLeft/></button>
 <span>原 {{p.Page}} {{p.Turn?p.Turn+'°':''}}</span>
 <button :disabled="offset+i===pages.length-1" aria-label="后移" @click="move(offset+i,offset+i+1)"><ChevronRight/></button>
 </div></article></div>
 <div class="bar">
 <template v-if="pages.length>limit">
 <button :disabled="!offset" @click="offset-=limit">上一组</button>
 <span>{{offset/limit+1}} / {{Math.ceil(pages.length/limit)}}</span>
 <button :disabled="offset+limit>=pages.length" @click="offset+=limit">下一组</button>
 </template>
 <button class="end" :disabled="!selected.length" @click="output(true)">提取选中页</button>
 <button class="primary" @click="output(false)">另存全部 {{pages.length}} 页</button>
 </div>
 </fieldset>
 <p role="status">{{message||'拖动排序，勾选后可批量操作。按当前顺序导出，关闭后放弃未保存的调整。'}}</p>
</dialog>
</template>
<style scoped>
dialog{width:min(1050px,95vw);max-height:94vh;border:1px solid var(--edge);background:var(--paper);color:var(--ink);border-radius:18px;padding:18px;font-size:14px}
dialog::backdrop{background:#15161a75}
fieldset{border:0;padding:0;margin:0;min-width:0}
.bar{display:flex;align-items:center;gap:8px;flex-wrap:wrap;margin-bottom:10px}
button,input{min-height:34px;padding:0 10px;border-radius:8px;gap:5px;font-size:13px}
input{width:135px;border:1px solid var(--edge);background:var(--paper);color:inherit;accent-color:var(--red)}
button:disabled{opacity:.4;cursor:default}
.end{margin-left:auto}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(142px,1fr));gap:12px;overflow:auto;max-height:calc(90vh - 205px);padding:12px;background:var(--bg);border-radius:12px;margin-bottom:12px}
article{background:var(--paper);border:2px solid transparent;border-radius:10px;cursor:grab}
article.chosen{border-color:var(--red);background:var(--tint)}
article .bar{justify-content:space-between;font-size:12px;gap:0;margin:0}
article button{border:none;background:none;padding:0 4px}
label{display:grid;place-items:center;position:relative;height:160px;cursor:pointer}
label input{position:absolute;left:6px;top:6px;width:17px;min-height:17px}
p{overflow-wrap:anywhere;font-size:13px;user-select:text}
</style>
