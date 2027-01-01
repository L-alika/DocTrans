<script setup lang="ts">
import {computed,nextTick,onBeforeUnmount,onMounted,ref} from 'vue'
import {desktop,type TextReviewPage,type TextReviewResult} from './bridge'

const props=defineProps<{id:number}>(),emit=defineEmits<{close:[]}>()
const api=desktop!, dialog=ref<HTMLDialogElement>(), reading=ref(false),copying=ref(false),saving=ref(false),cancelling=ref(false)
const page=ref<TextReviewPage|null>(null),version=ref(''),total=ref(0),goto=ref(1),selectedPage=ref(1)
const notice=ref(''),error=ref(''),result=ref<TextReviewResult|null>(null),exportScope=ref<'current'|'all'>('current')
const reader=ref<HTMLTextAreaElement>(),jump=ref<HTMLInputElement>()
const busy=computed(()=>reading.value||copying.value||saving.value)
const canExport=computed(()=>!!version.value&&!!page.value&&!busy.value&&(exportScope.value==='all'||page.value.Status!=='unreadable'))
const labels={text:'已有文字',blank:'结构空白','no-text':'没有可提取文字',unreadable:'此页无法完整提取'}
let closed=false,seq=0,token='',stop:(()=>void)|undefined
async function load(n:number){
 if(busy.value||!Number.isInteger(n)||n<1||(total.value&&n>total.value))return
 const my=++seq,expected=version.value
 reading.value=true;error.value='';notice.value='';page.value=null;result.value=null;exportScope.value='current'
 selectedPage.value=n;goto.value=n
 try{
   const p=await api.ReviewTextPage(props.id,n,expected)
   if(closed||my!==seq)return
   if(!p||!p.Version||p.Page!==n||!Number.isInteger(p.Pages)||p.Pages<n||
      (expected&&p.Version!==expected)||(total.value&&p.Pages!==total.value)||!Object.prototype.hasOwnProperty.call(labels,p.Status)||
      (p.Status==='text'&&(typeof p.Text!=='string'||!p.Text.trim()))||(p.Status!=='text'&&!!p.Text)){
     throw Error('文字层回执与当前文档或页号不一致，未展示')
   }
   version.value=p.Version;total.value=p.Pages;page.value=p
 }catch(e){if(!closed&&my===seq){error.value=String(e);page.value=null}}
 finally{if(!closed&&my===seq)reading.value=false}
 if(!closed){await nextTick();if(reader.value)reader.value.scrollTop=0}
}
function jumpTo(){
 const n=goto.value
 if(!Number.isInteger(n)||n<1||n>total.value){error.value='请输入 1 至 '+total.value+' 的物理页号。';return}
 void load(n)
}
async function copy(){
 if(busy.value||page.value?.Status!=='text')return
 copying.value=true;notice.value='';error.value=''
 try{await api.CopyTextReview(props.id,page.value.Page,version.value);notice.value='已复制当前页文字。分享前请核对不可见或被遮盖的内容。'}
 catch(e){error.value='未确认复制成功：'+String(e)}
 finally{copying.value=false}
}
async function save(){
 if(!canExport.value||!page.value)return
 const n=exportScope.value==='all'?0:page.value.Page,v=version.value,expected=n===0?total.value:1
 token=(globalThis.crypto?.randomUUID?.()||Date.now().toString(36)+'-'+Math.random().toString(36).slice(2))
 saving.value=true;cancelling.value=false;result.value=null;error.value='';notice.value='请选择 TXT 保存目录…'
 try{
  const r=await api.ExportTextReview(props.id,n,v,token)
  if(r?.Cancelled){notice.value='已取消，本次未生成 TXT。';return}
  if(!r?.Dir||!r.FileName||r.Pages!==expected||![r.TextPages,r.BlankPages,r.NoTextPages].every(n=>Number.isInteger(n)&&n>=0)||r.TextPages+r.BlankPages+r.NoTextPages!==expected){
   error.value='未获得完整导出回执，请核对保存位置。';notice.value='';return
  }
  result.value=r;notice.value=''
 }catch(e){error.value=String(e);notice.value=''}
 finally{token='';saving.value=false;cancelling.value=false}
}
async function cancel(){
 if(!saving.value||cancelling.value||!token)return
 cancelling.value=true
 try{
  const accepted=await api.CancelTextReviewExport(token)
  notice.value=accepted?'正在取消，正在安全清理未发布的临时内容…':'操作已进入完成阶段，等待实际回执…'
 }catch(e){error.value='未能确认取消：'+String(e);cancelling.value=false}
}
function close(){if(!busy.value)emit('close')}
onMounted(()=>{
 dialog.value?.showModal()
 const rt=window.runtime
 if(rt)stop=rt.EventsOn('text-review-step',s=>{
   if(saving.value&&!cancelling.value&&token&&s?.Token===token&&Number.isInteger(s.Done)&&Number.isInteger(s.Total))notice.value='读取第 '+s.Done+' / '+s.Total+' 个待导出页…'
 })
 void load(1)
})
onBeforeUnmount(()=>{closed=true;++seq;stop?.()})
</script>
<template>
<dialog ref="dialog" class="text-review" :class="{loaded:total>0}" aria-labelledby="text-title" @cancel.prevent="close">
 <header><div><h2 id="text-title">查看文字层</h2><p>按实际页序读取原有文字，不调用 OCR，不改变原件。</p></div><button :disabled="busy" aria-label="关闭文字层查看" @click="close">关闭</button></header>
 <p class="warn">文字层可能包含透明、隐藏或被遮盖的文字。文字顺序、识别准确度及完整性都需人工核对；复制或导出前，请确认不会泄露这些内容。不是对批注、表单值或签名外观的完整提取，也不保证视觉脱敏。</p>
 <p v-if="page?.SignaturePresent" class="hint">检测到签名相关结构：本次只读，未校验签名有效性；TXT 不是签名文档。</p>
 <div v-if="total" class="nav">
  <button :disabled="busy||selectedPage<=1" @click="load(selectedPage-1)" aria-label="上一文字页">上一页</button>
  <span>物理页 {{selectedPage}} / {{total}}</span>
  <button :disabled="busy||selectedPage>=total" @click="load(selectedPage+1)" aria-label="下一文字页">下一页</button>
  <label>跳到第几页<input ref="jump" v-model.number="goto" type="number" min="1" :max="total" :disabled="busy" @keydown.enter.prevent="!$event.isComposing&&jumpTo()"></label>
  <button :disabled="busy" @click="jumpTo">前往</button>
 </div>
 <p v-if="reading" role="status">正在核实当前页文字层…</p>
 <div class="text-body">
  <template v-if="page">
    <div class="status-line"><b :class="{bad:page.Status==='unreadable'}">{{labels[page.Status]}}</b><span>{{page.Format}} · 第 {{page.Page}} 页</span></div>
    <p>{{page.Message}}</p>
    <textarea v-if="page.Status==='text'" ref="reader" :value="page.Text" readonly aria-label="本页已有文字" spellcheck="false"></textarea>
    <div v-else class="no-text">
      <span v-if="page.Status==='blank'">这是结构空白，不代表对视觉空白进行测量。</span>
      <span v-else-if="page.Status==='no-text'">可能为图片扫描件或图形，没有可提取文字。不会自动重新识别。</span>
      <span v-else>请核对原文。可以查看其它物理页；不会把本页当作空白页导出。</span>
    </div>
  </template>
  <p v-if="error" role="alert" class="bad">{{error}}</p>
  <p v-if="notice" role="status">{{notice}}</p>
  <div v-if="result" class="receipt" role="status">
    已另存 UTF-8 TXT：{{result.Pages}} 页（有文字 {{result.TextPages}}，结构空白 {{result.BlankPages}}，无文字 {{result.NoTextPages}}）。
    <br><span>{{result.Dir}} / {{result.FileName}}</span>
  </div>
 </div>
 <footer>
  <button v-if="page" :disabled="busy||page.Status!=='text'" @click="copy">复制本页文字</button>
  <span v-if="page&&exportScope==='all'" class="hint">任一页无法完整提取即停止，不生成部分 TXT。</span>
  <label v-if="page">导出范围<select v-model="exportScope" :disabled="busy"><option value="current">当前页</option><option value="all">全部物理页</option></select></label>
  <button class="primary" v-if="page" :disabled="!canExport" @click="save">另存 UTF-8 TXT</button>
  <button v-if="saving" :disabled="cancelling" @click="cancel">取消导出</button>
 </footer>
</dialog>
</template>
<style scoped>
.text-review{width:min(860px,calc(100vw - 20px));max-height:calc(100vh - 20px);overflow:hidden;border:1px solid var(--edge);border-radius:13px;background:var(--paper);color:var(--ink);padding:16px;box-sizing:border-box}
.text-review[open]{display:flex;flex-direction:column;gap:9px}
.text-review.loaded[open]{height:min(700px,calc(100vh - 20px))}
.text-review::backdrop{background:#17131699}
header,.nav,.status-line,footer{display:flex;align-items:center;flex-wrap:wrap;gap:7px 10px}
header{justify-content:space-between;flex-shrink:0;padding:0}h2{font-size:17px;margin:0}p{font-size:13px;line-height:1.5;margin:3px 0;color:var(--muted)}
.warn{border:1px solid var(--edge);border-radius:7px;background:var(--tint);color:var(--ink);padding:8px;overflow-wrap:anywhere}
.nav{flex-shrink:0}.nav label,footer label{display:inline-flex;align-items:center;gap:5px;font-size:13px;max-width:100%;flex-wrap:wrap}.nav input{width:4.5em}
.nav input,footer select{min-width:0;box-sizing:border-box;padding:5px;background:var(--paper);border:1px solid var(--edge);color:var(--ink);border-radius:5px;font:inherit}
.text-body{overflow:auto;min-height:0;flex:1;display:flex;flex-direction:column;gap:5px}
.status-line{font-size:14px}.status-line span{font-size:12px;color:var(--muted)}
textarea{resize:none;box-sizing:border-box;width:100%;min-height:120px;height:clamp(120px,38vh,380px);border:1px solid var(--edge);border-radius:8px;padding:10px;color:var(--ink);background:var(--paper);font:14px/1.6 system-ui,'Microsoft YaHei',sans-serif;white-space:pre-wrap;overflow-wrap:anywhere;user-select:text}
.no-text{border:1px dashed var(--edge);border-radius:7px;padding:14px;color:var(--muted);font-size:13px;line-height:1.5}.bad{color:var(--red)}.receipt{border:1px solid var(--edge);border-radius:7px;padding:8px;overflow-wrap:anywhere;user-select:text;font-size:13px}
footer{border-top:1px solid var(--edge);justify-content:flex-end;padding:8px 0 0;flex-shrink:0}
@media(max-width:540px){.text-review{padding:10px;gap:6px}.warn{padding:6px;font-size:12px}.nav{gap:5px}.nav button{padding:5px 7px}.nav label{font-size:12px}.text-body textarea{height:clamp(100px,29vh,220px)}footer{justify-content:flex-start;gap:5px}}
</style>
