<script setup lang="ts">
import {computed, nextTick, onMounted, onBeforeUnmount, ref, shallowRef, watch} from 'vue'
import {getDocument, GlobalWorkerOptions, type PDFDocumentProxy, type PDFDocumentLoadingTask, type RenderTask} from 'pdfjs-dist'
import worker from 'pdfjs-dist/build/pdf.worker.min.mjs?url'
import {desktop, type PageNumberInfo, type PageNumberOptions, type PageNumberResult} from './bridge'

GlobalWorkerOptions.workerSrc=worker
const props=defineProps<{id:number}>(), emit=defineEmits<{close:[]}>()
const dialog=ref<HTMLDialogElement>(), canvas=ref<HTMLCanvasElement>()
const info=ref<PageNumberInfo|null>(null), doc=shallowRef<PDFDocumentProxy>()
const chosen=ref<PageNumberOptions>({First:1,Last:1,Start:1,FontSize:12,Position:'center'})
const viewing=ref(1), result=ref<PageNumberResult|null>(null)
const checking=ref(true), painting=ref(false), saving=ref(false)
const error=ref(''), previewError=ref(''), status=ref('')
const request=new AbortController()
let loading:PDFDocumentLoadingTask|undefined, render:RenderTask|undefined, sequence=0, closed=false
const valid=computed(()=>{
  const {First,Last,Start,FontSize,Position}=chosen.value
  return !!info.value && [First,Last,Start,FontSize].every(Number.isInteger) &&
    First>=1 && Last>=First && Last<=info.value.Pages && Start>=1 && Start+Last-First<=999999 &&
    FontSize>=8 && FontSize<=18 && ['left','center','right'].includes(Position)
})
const previewLabel=computed(()=>{
 const o=chosen.value,n=viewing.value
 return !valid.value || n<o.First || n>o.Last ? '' : String(o.Start+n-o.First)
})
async function init(){
  checking.value=true;error.value='';previewError.value=''
  info.value=null
  try{
    const i=await desktop!.PageNumberInfo(props.id)
    if(!i?.Version||!Number.isInteger(i.Pages)||i.Pages<1)throw Error('未取得可用 PDF 信息')
    if(closed)return
    const r=await fetch('./preview/'+props.id,{signal:request.signal,cache:'no-store'})
    if(!r.ok)throw Error(await r.text())
    if(r.headers.get('X-Document')!==i.Version)throw Error('源文件已变化，请关闭后重新选择')
    const data=await r.arrayBuffer();if(closed)return
    loading=getDocument({data,isEvalSupported:false,cMapUrl:new URL('./cmaps/',location.href).href,cMapPacked:true,standardFontDataUrl:new URL('./standard_fonts/',location.href).href})
    const loaded=await loading.promise
    if(closed)return
    if(loaded.numPages!==i.Pages)throw Error('预览页数不一致，请重新选择文件')
    chosen.value.Last=i.Pages;info.value=i;doc.value=loaded
  }catch(e){error.value=String(e)}
  finally{checking.value=false}
}
async function paint(){
  const pdf=doc.value,i=info.value, token=++sequence,n=viewing.value,label=previewLabel.value,o={...chosen.value}
  render?.cancel();render=undefined
  if(!pdf||!i||closed)return
  painting.value=true;previewError.value=''
  try{
    const page=await pdf.getPage(n);if(token!==sequence||closed)return
    const natural=page.getViewport({scale:1})
    const scale=Math.min(385/natural.width,445/natural.height,2)
    const viewport=page.getViewport({scale})
    const buffer=document.createElement('canvas');buffer.width=Math.ceil(viewport.width);buffer.height=Math.ceil(viewport.height)
    const cx=buffer.getContext('2d')!;const job=page.render({canvasContext:cx,viewport})
    render=job;await job.promise
    if(token!==sequence||closed)return
    if(label){
      // Canvas preview uses the same visual margin/position as Go. Standard
      // Helvetica's digit widths are 0.556 em; exact glyph shapes may vary.
      cx.font=o.FontSize*scale+'px Arial, sans-serif'
      cx.fillStyle='black';cx.textAlign=o.Position
      const x=o.Position==='left'?i.Margin*scale:o.Position==='right'?viewport.width-i.Margin*scale:viewport.width/2
      cx.fillText(label,x,viewport.height-i.Margin*scale)
    }
    await nextTick()
    if(token!==sequence||closed||!canvas.value)return
    canvas.value.width=buffer.width;canvas.value.height=buffer.height
    canvas.value.getContext('2d')!.drawImage(buffer,0,0)
  }catch(e){if(token===sequence&&!closed)previewError.value='无法预览当前页面：'+String(e)}
  finally{if(token===sequence){painting.value=false;render=undefined}}
}
watch([doc,info,viewing,chosen],paint,{deep:true,flush:'post'})
watch(()=>chosen.value.First,n=>{if(Number.isInteger(n)&&n>=1&&n<=(info.value?.Pages||0))viewing.value=n})
async function save(){
  const i=info.value
  if(!i||saving.value||!valid.value||painting.value||previewError.value||result.value)return
  saving.value=true;error.value='';status.value='请选择新 PDF 保存位置…'
  try{
    const o={...chosen.value}
    const r=await desktop!.NumberPages(props.id,i.Version,o)
    if(!r?.Dir){status.value='已取消保存；原件未改动。';return}
    if(r.Pages!==i.Pages||r.Numbered!==o.Last-o.First+1||r.FileName!=='numbered.pdf'){status.value='';error.value='结果回执不完整，请核对保存目录；未确认成功。';return}
    result.value=r;status.value=''
  }catch(e){error.value=String(e);status.value=''}
  finally{saving.value=false}
}
function close(){if(!saving.value)emit('close')}
onMounted(()=>{dialog.value?.showModal();void init()})
onBeforeUnmount(()=>{closed=true;++sequence;request.abort();render?.cancel();void loading?.destroy()})
</script>
<template>
<dialog ref="dialog" class="number-dialog" aria-labelledby="numbers-title" @cancel.prevent="close">
  <header><div><h2 id="numbers-title">添加 PDF 页码</h2><p>按物理页顺序编号，保留原件与可搜索文字。</p></div><button :disabled="saving" @click="close" aria-label="关闭页码设置">关闭</button></header>
  <p v-if="checking" role="status">正在核对 PDF…</p>
  <div v-if="info" class="numberbody">
    <section>
      <fieldset :disabled="saving||!!result" aria-label="页码参数">
        <legend>范围与编号（共 {{info.Pages}} 页）</legend>
        <div class="pairs"><label>从第几页<input type="number" min="1" :max="info.Pages" step="1" v-model.number="chosen.First"></label>
        <label>到第几页<input type="number" min="1" :max="info.Pages" step="1" v-model.number="chosen.Last"></label></div>
        <label>起始编号<input type="number" min="1" max="999999" step="1" v-model.number="chosen.Start"></label>
        <label>页脚位置<select v-model="chosen.Position"><option value="left">左侧</option><option value="center">居中</option><option value="right">右侧</option></select></label>
        <label>字号（磅）<input type="number" min="8" max="18" step="1" v-model.number="chosen.FontSize"></label>
      </fieldset>
      <p v-if="valid">将在第 {{chosen.First}}–{{chosen.Last}} 页添加 {{chosen.Start}}–{{chosen.Start+chosen.Last-chosen.First}}；其余页面不加页码。</p>
      <p v-else class="error">请填写合法页范围、编号和字号。</p>
      <p>页脚边距约 8.5 毫米。请在预览中确认不遮挡原页脚内容；现有页码不会自动移除。扫描档案请先对原件质检，页脚编号可能掩盖原有空白页。签名、加密、复杂表单及标准合规 PDF 暂不支持。</p>
    </section>
    <section class="preview">
      <div class="preview-nav"><button :disabled="viewing<=1" @click="--viewing" aria-label="前一预览页">上一页</button><span>第 {{viewing}} / {{info.Pages}} 页</span><button :disabled="viewing>=info.Pages" @click="++viewing" aria-label="后一预览页">下一页</button></div>
      <div class="paper"><canvas ref="canvas" :aria-label="'PDF 第 '+viewing+' 页的页码预览'"></canvas></div>
      <p v-if="painting" role="status">正在更新页面…</p>
      <p v-else-if="previewError" class="error">{{previewError}}</p>
      <p v-else>位置预览 · {{previewLabel?'编号 '+previewLabel:'本页不添加编号'}}</p>
    </section>
  </div>
  <p v-if="error" role="alert" class="error">{{error}}</p>
  <p v-if="status" role="status">{{status}}</p>
  <p v-if="result" role="status" class="receipt">已另存 {{result.Numbered}} 页编号的新 PDF（共 {{result.Pages}} 页）：<br><span>{{result.Dir}} / {{result.FileName}}</span></p>
  <footer><button :disabled="saving" @click="close">{{result?'完成':'返回'}}</button><button v-if="!result" class="primary" :disabled="!valid||saving||painting||!!previewError" @click="save">{{saving?'处理中…':'另存新 PDF'}}</button></footer>
</dialog>
</template>
<style scoped>
.number-dialog{color:var(--ink);background:var(--paper);border:1px solid var(--edge);border-radius:14px;padding:18px;width:min(820px,calc(100vw - 24px));max-height:calc(100vh - 24px);overflow:auto;box-sizing:border-box}.number-dialog::backdrop{background:#17131699}
header,footer,.preview-nav{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap}header h2{font-size:18px;margin:0}p{font-size:13px;line-height:1.6;color:var(--muted);margin:6px 0}footer{justify-content:flex-end;border-top:1px solid var(--edge);padding-block:10px;margin-top:12px;position:sticky;bottom:-18px;background:var(--paper);z-index:1}.numberbody{display:grid;grid-template-columns:minmax(230px,1fr) minmax(0,1.4fr);gap:16px;margin-top:12px}fieldset{border:1px solid var(--edge);border-radius:8px;margin:0;padding:10px;display:grid;gap:10px;min-width:0}legend{font-size:14px;font-weight:600}label{display:grid;gap:4px;font-size:13px;min-width:0}input,select{width:100%;min-width:0;box-sizing:border-box}.pairs{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px}.preview{min-width:0}.preview-nav{font-size:13px}.paper{background:var(--edge);text-align:center;padding:5px;margin-top:8px;min-height:90px}.paper canvas{max-width:100%;height:auto;display:block;margin:auto;background:white}.error{color:var(--red)}.receipt span{overflow-wrap:anywhere;user-select:text}
@media(max-width:620px){.numberbody{grid-template-columns:minmax(0,1fr)}.number-dialog{padding:12px}footer{bottom:-12px}.paper canvas{max-height:300px;object-fit:contain}}
</style>
