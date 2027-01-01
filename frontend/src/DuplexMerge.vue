<script setup lang="ts">
import {computed,onMounted,onBeforeUnmount,ref,shallowRef,watch} from 'vue'
import {getDocument,GlobalWorkerOptions,type PDFDocumentProxy,type PDFDocumentLoadingTask} from 'pdfjs-dist'
import worker from 'pdfjs-dist/build/pdf.worker.min.mjs?url'
import {desktop,type DuplexReview} from './bridge'
import {leaf} from './conversionDesk'
import {planDuplex,type DuplexOrder} from './duplexPlan'
import DuplexThumb from './DuplexThumb.vue'
GlobalWorkerOptions.workerSrc=worker
const props=defineProps<{id:number}>()
const emit=defineEmits<{close:[]}>()
const dialog=ref<HTMLDialogElement>(), review=ref<DuplexReview>()
const docs=shallowRef<[PDFDocumentProxy,PDFDocumentProxy]>()
const front=ref<0|1|2>(0),backOrder=ref<DuplexOrder|''>(''),tail=ref(false),confirmed=ref(false)
const saving=ref(false),loading=ref(false),problem=ref(''),notice=ref(''),renderFailed=ref(false)
const ready=ref(new Set<string>()),offset=ref(0),limit=8
const plan=computed(()=>planDuplex(review.value?[review.value.Sources[0].Pages,review.value.Sources[1].Pages]:[0,0],front.value,backOrder.value))
const visible=computed(()=>plan.value.items.slice(offset.value,offset.value+limit))
const pageKey=(side:number,page:number)=>side+':'+page
const rendered=computed(()=>visible.value.length>0&&visible.value.every(x=>ready.value.has(pageKey(x.side,x.page))))
const canSave=computed(()=>!!docs.value&&!loading.value&&!saving.value&&!problem.value&&!renderFailed.value&&rendered.value&&!plan.value.problem&&confirmed.value&&(!plan.value.tail||tail.value))
watch([front,backOrder],()=>{offset.value=0;tail.value=false;confirmed.value=false;notice.value=''})
watch(tail,()=>{confirmed.value=false})
let tasks:PDFDocumentLoadingTask[]=[],abort:AbortController|undefined,closed=false,run=0
function dispose(){
 abort?.abort();const prior=review.value?.Token;review.value=undefined;docs.value=undefined
 if(prior)void desktop!.CloseDuplex(prior).catch(()=>{})
 for(const d of tasks)void d.destroy().catch(()=>{})
 tasks=[]
}
async function load(){
 if(loading.value||saving.value)return
 dispose();const n=++run;loading.value=true;problem.value='';notice.value='';ready.value.clear();renderFailed.value=false
 front.value=0;backOrder.value='';tail.value=false;confirmed.value=false;offset.value=0
 const signal=(abort=new AbortController()).signal
 try{
  const r=await desktop!.InspectDuplex(props.id)
  if(closed||run!==n){await desktop!.CloseDuplex(r.Token).catch(()=>{});return}
  if(!r.Token||!Array.isArray(r.Sources)||r.Sources.length!==2){if(r.Token)void desktop!.CloseDuplex(r.Token).catch(()=>{});throw Error('预检返回不完整')}
  review.value=r
  const ps=await Promise.all(r.Sources.map(async (source,i)=>{
   const response=await fetch('./duplex-preview/'+props.id+'/'+(i+1),{signal,cache:'no-store',headers:{'X-Duplex-Token':r.Token}})
   if(!response.ok)throw Error('原件无法预览或预检已过期，请重新读取')
   const data=await response.arrayBuffer()
   if(closed||run!==n||signal.aborted)throw Error('预览已取消')
   const t=getDocument({data,isEvalSupported:false,cMapUrl:new URL('./cmaps/',location.href).href,cMapPacked:true,standardFontDataUrl:new URL('./standard_fonts/',location.href).href})
   tasks.push(t);const doc=await t.promise
   if(doc.numPages!==source.Pages)throw Error('预览页数与预检不一致')
   return doc
  }))
  if(!closed&&run===n)docs.value=[ps[0],ps[1]]
 }catch(e){if(!closed&&run===n){problem.value=String(e);dispose()}}
 finally{if(!closed&&run===n)loading.value=false}
}
async function save(){
 if(!canSave.value||!review.value||!front.value||!backOrder.value)return
 saving.value=true;notice.value='请选择保存位置，原件不变。'
 try{
  const r=await desktop!.ExportDuplex(props.id,review.value.Token,{Front:front.value,BackOrder:backOrder.value,ConfirmTail:plan.value.tail&&tail.value,Confirmed:true})
  if(r.Dir&&r.Pages===plan.value.items.length)notice.value='已保存 '+r.Pages+' 页 · '+r.Dir+'\\duplex.pdf'
  else if(!r.Dir)notice.value='已取消保存'
  else throw Error('输出页数回执不一致，请核对结果')
 }catch(e){problem.value=String(e);confirmed.value=false}
 finally{saving.value=false}
}
function close(){if(!saving.value)emit('close')}
onMounted(()=>{dialog.value?.showModal();void load()})
onBeforeUnmount(()=>{closed=true;run++;dispose()})
</script>
<template>
<dialog ref="dialog" aria-label="正反面扫描合并" @cancel.prevent="close">
 <header><h2>正反面扫描合并</h2><button :disabled="saving" @click="close">关闭</button></header>
 <p class="lead">选择哪份文件是正面，并核对反面页序。只生成新 PDF，不修改原件。</p>
 <p v-if="loading" role="status">正在核实两份原件、页数和页面资源…</p>
 <p v-if="problem||renderFailed" role="alert">{{problem||'页面缩略图无法完整显示，已暂停导出。请重新预检。'}} <button :disabled="loading||saving" @click="load">重新预检</button></p>
 <fieldset v-if="review&&docs" :disabled="saving">
 <legend>正面来源</legend>
 <div class="sources">
 <label v-for="(s,i) in review.Sources" :key="i" :class="{chosen:front===i+1}">
  <input type="radio" v-model="front" name="duplex-front" :value="i+1"/>
  <span><b :title="s.Path">{{leaf(s.Path)}}</b><small>文件 {{i+1}} · {{s.Pages}} 页<span v-if="front"> · {{front===i+1?'正面':'反面'}}</span></small></span>
 </label>
 </div>
 <label class="row">反面扫描顺序
 <select v-model="backOrder" aria-label="反面扫描顺序">
 <option value="" disabled>请选择顺序</option>
 <option value="same">保持原顺序（第一张反面在前）</option>
 <option value="reverse">倒序（最后一张反面在前）</option>
 </select></label>
 <p v-if="plan.problem" role="status">{{plan.problem}}</p>
 <label class="tail" v-if="plan.tail&&!plan.problem">
  <input type="checkbox" v-model="tail"/>正面多 1 页：确认最后一张纸只有正面，不插入空白页
 </label>
 <template v-if="plan.items.length">
  <div class="row counts"><b>预计输出 {{plan.items.length}} 页</b><span>以下为实际原页缩略图按输出顺序排列</span></div>
  <div class="duplex-grid">
   <article v-for="(item,i) in visible" :key="pageKey(item.side,item.page)">
    <div class="thumb">
     <DuplexThumb :doc="docs[item.side-1]" :page="item.page" @ready="ready.add(pageKey(item.side,item.page))" @failed="renderFailed=true"/>
    </div>
    <b>第 {{offset+i+1}} 页</b><small>{{item.face}} · 文件 {{item.side}} 原 {{item.page}} 页</small>
   </article>
  </div>
  <div class="row pages">
   <button :disabled="offset===0" @click="offset=Math.max(0,offset-limit)">上一组</button>
   <span>{{offset/limit+1}} / {{Math.ceil(plan.items.length/limit)}}</span>
   <button :disabled="offset+limit>=plan.items.length" @click="offset+=limit">下一组</button>
   <span v-if="!rendered&&!renderFailed">正在渲染本组缩略图…</span>
  </div>
  <label class="tail"><input type="checkbox" v-model="confirmed" :disabled="!rendered||renderFailed"/>已核对正反面文件及页序</label>
 </template>
 </fieldset>
 <footer><p role="status">{{notice||'仅合并普通扫描页；签名、加密、复杂交互及规范 PDF 不支持。'}}</p>
 <button class="primary" :disabled="!canSave" @click="save">{{saving?'正在保存…':'另存合并 PDF'}}</button></footer>
</dialog>
</template>
<style scoped>
dialog{width:min(900px,94vw);max-height:94vh;overflow:auto;border:1px solid var(--edge);background:var(--paper);color:var(--ink);border-radius:14px;padding:16px;font-size:14px}
dialog::backdrop{background:#15161a75}
dialog header,footer,.row{display:flex;gap:8px;align-items:center;flex-wrap:wrap;justify-content:space-between}
dialog h2{font-size:18px;margin:0}
.lead,small,.counts span{color:var(--muted)}
dialog p{line-height:1.5;overflow-wrap:anywhere;margin:8px 0}
button,select{min-height:34px;padding:4px 9px;max-width:100%;border:1px solid var(--edge);border-radius:8px;background:var(--paper);color:var(--ink)}
button.primary{background:var(--red);color:white;border-color:var(--red)}
button:disabled{opacity:.45}
fieldset{border:0;padding:0;min-width:0;margin:10px 0}legend{font-weight:650;margin-bottom:6px}
.sources{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(240px,100%),1fr));gap:8px;margin-bottom:12px}
.sources label{display:flex;gap:8px;align-items:center;min-width:0;padding:9px;border:1px solid var(--edge);border-radius:8px}
.sources label span{min-width:0}.sources b,.sources small{display:block;overflow-wrap:anywhere}.chosen{border-color:var(--red)!important;background:var(--tint)}
input{accent-color:var(--red)}.tail{display:flex;align-items:flex-start;gap:6px;margin:8px 0;line-height:1.5}
.duplex-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(min(145px,100%),1fr));gap:8px;margin:8px 0}
.duplex-grid article{min-width:0;display:flex;flex-direction:column;align-items:center;gap:3px;padding:8px;background:var(--bg);border-radius:8px;text-align:center}
.thumb{display:grid;place-items:center;width:100%;height:140px;min-width:0}
.pages{justify-content:center;margin:6px 0}
footer{border-top:1px solid var(--edge);padding-top:8px}footer p{flex:1 1 240px}
</style>
