<script setup lang="ts">
import {computed,nextTick,onBeforeUnmount,onMounted,ref,watch} from 'vue'
import {Search} from 'lucide-vue-next'
import type {Row,Task} from './bridge'
import {tools,type Tool} from './conversionDesk'
import {currentToolMatch,findTools} from './toolDiscovery'

const props=defineProps<{disabled:boolean;selected?:Tool;recommended?:Tool;batch?:Task;rows:Row[]}>()
const emit=defineEmits<{choose:[id:Tool];'open-change':[value:boolean]}>()
const dialog=ref<HTMLDialogElement>(),trigger=ref<HTMLButtonElement>(),input=ref<HTMLInputElement>(),list=ref<HTMLUListElement>()
const opened=ref(false),query=ref(''),hideMismatch=ref(false),composing=ref(false)
let opener:HTMLElement|null=null
const hasBatch=computed(()=>props.batch?.Status==='done'&&!!props.batch.Count)
const all=computed(()=>findTools(query.value,tools).map(entry=>({entry,match:currentToolMatch(entry.id,props.batch,props.rows)})))
const shown=computed(()=>hideMismatch.value&&hasBatch.value?all.value.filter(v=>v.match.state!=='mismatch'):all.value)
const hiddenCount=computed(()=>all.value.length-shown.value.length)
async function open(){
 if(props.disabled||opened.value||document.querySelector('dialog[open]'))return
 opener=document.activeElement instanceof HTMLElement?document.activeElement:null
 query.value='';hideMismatch.value=false;composing.value=false
 opened.value=true;emit('open-change',true)
 await nextTick()
 if(!dialog.value||!opened.value)return
 dialog.value.showModal()
 input.value?.focus()
}
function close(){
 if(!opened.value)return
 dialog.value?.close()
 opened.value=false;composing.value=false;emit('open-change',false)
 const restore=opener;opener=null
 if(restore?.isConnected&&!((restore as HTMLButtonElement).disabled)){
   restore.focus({preventScroll:true})
 }else trigger.value?.focus({preventScroll:true})
}
function choose(id:Tool){
 if(props.disabled||!opened.value)return
 // Returning a tool ID changes selection only. It never invokes conversion.
 emit('choose',id);close()
}
function isComposing(e:KeyboardEvent){return composing.value||e.isComposing||e.keyCode===229}
function shortcut(e:KeyboardEvent){
 if(e.defaultPrevented||e.repeat||e.isComposing||e.keyCode===229||!e.ctrlKey||e.altKey||e.metaKey||e.shiftKey||e.key.toLowerCase()!=='k'||opened.value||props.disabled)return
 const target=e.target
 if(target instanceof Element&&target.closest('input:not([type=radio]),textarea,select,[contenteditable=true],dialog'))return
 e.preventDefault();void open()
}
function buttons(){return Array.from(list.value?.querySelectorAll<HTMLButtonElement>('button[data-tool]')||[])}
function moveFocus(e:KeyboardEvent){
 if(isComposing(e))return
 const b=buttons()
 if(!b.length)return
 if(e.key==='Enter'&&e.target===input.value){
   e.preventDefault()
   if(b.length===1&&!props.disabled)b[0].click()
   else b[0].focus()
   return
 }
 const index=b.indexOf(document.activeElement as HTMLButtonElement)
 if(index<0&&e.target!==input.value)return
 let target=-1
 if(e.key==='ArrowDown')target=Math.min(index+1,b.length-1)
 else if(e.key==='ArrowUp')target=index<=0?b.length-1:index-1
 else if(index>=0&&e.key==='Home')target=0
 else if(index>=0&&e.key==='End')target=b.length-1
 else return
 e.preventDefault();b[target]?.focus()
}
function escape(e:KeyboardEvent){
 if(e.key==='Escape'&&isComposing(e)){e.preventDefault();return}
 if(e.key==='Escape'){e.preventDefault();close()}
}
watch(()=>props.disabled,v=>{if(v&&opened.value)close()})
watch(hasBatch,on=>{if(!on)hideMismatch.value=false})
watch(shown,async()=>{if(opened.value){await nextTick();if(opened.value&&!dialog.value?.contains(document.activeElement))input.value?.focus()}})
onMounted(()=>document.addEventListener('keydown',shortcut))
onBeforeUnmount(()=>{document.removeEventListener('keydown',shortcut);if(opened.value){dialog.value?.close();emit('open-change',false)}})
</script>
<template>
<button ref="trigger" class="find-tool" :disabled="disabled" aria-haspopup="dialog" aria-keyshortcuts="Control+K" title="按名称或用途查找 (Ctrl+K)" @click="open"><Search :size="15" aria-hidden="true"/>查找工具</button>
<dialog v-if="opened" ref="dialog" class="finder" aria-labelledby="finder-title" @cancel.prevent="!composing&&close()" @keydown="escape">
  <header>
    <div><h2 id="finder-title">查找工具</h2><p>输入想做的事情，选择工具后再确认转换。</p></div>
    <button aria-label="关闭工具查找" @click="close">关闭</button>
  </header>
  <div class="search-row">
    <label for="tool-search">按名称或用途</label>
    <input ref="input" id="tool-search" v-model="query" placeholder="例如：识别文字、页脚编号、压缩 PDF" type="search" maxlength="120" aria-describedby="finder-help" autocomplete="off" @keydown="moveFocus" @compositionstart="composing=true" @compositionend="composing=false">
  </div>
  <div class="filter-row">
    <label v-if="hasBatch"><input type="checkbox" v-model="hideMismatch">隐藏当前批次不匹配的工具</label>
    <span class="count" role="status">{{shown.length}} 个工具<span v-if="hiddenCount">，另有 {{hiddenCount}} 项已隐藏</span></span>
  </div>
  <p id="finder-help">仅按已扫描文件类型、数量和已读取格式判断；执行前还要检查组件与全部文件。</p>
  <ul ref="list" aria-label="工具查找结果" @keydown="moveFocus">
    <li v-for="{entry,match} in shown" :key="entry.id">
      <button :data-tool="entry.id" :aria-current="selected===entry.id?'true':undefined" :disabled="disabled" @click="choose(entry.id)">
        <span class="result-head"><strong>{{entry.title}}</strong><small>{{entry.group}}</small><b v-if="selected===entry.id" class="tag">当前工具</b><b v-else-if="recommended===entry.id" class="tag">模式推荐</b></span>
        <span class="detail">{{entry.detail}}</span>
        <span class="compat"><span class="match-state" :class="match.state">{{match.label}}</span><span>{{match.detail}}</span></span>
      </button>
    </li>
  </ul>
  <div v-if="!shown.length" class="empty" role="status">
    <b>{{hiddenCount?'有搜索结果，但不适用于当前批次。':'未找到相关工具。'}}</b>
    <p>{{hiddenCount?'可显示全部匹配搜索词的工具，或先更换文件。':'可尝试简短的关键词，例如 OCR、页码或合并。'}}</p>
    <button v-if="hiddenCount" @click="hideMismatch=false">显示不匹配工具</button>
    <button v-else @click="query='';input?.focus()">清空搜索</button>
  </div>
  <footer><p>↑ ↓ 移动 · Enter 选择（多项时先定位）· Esc 关闭。不会自动转换。</p></footer>
</dialog>
</template>
<style scoped>
.find-tool{display:inline-flex;align-items:center;gap:5px;font-size:13px;white-space:nowrap;background:var(--paper);color:var(--ink)}
.finder{border:1px solid var(--edge);border-radius:13px;width:min(690px,calc(100vw - 20px));max-height:calc(100vh - 22px);padding:16px;color:var(--ink);background:var(--paper);overflow:hidden}
.finder[open]{display:flex;flex-direction:column;gap:9px}
.finder::backdrop{background:#17131688}
header,.filter-row,.result-head,.compat{display:flex;align-items:center;flex-wrap:wrap;gap:5px 9px}
header{justify-content:space-between;flex-shrink:0}
header h2{font-size:17px;line-height:1.4;margin:0}
p{margin:3px 0;line-height:1.55;font-size:13px;color:var(--muted)}
.search-row{display:grid;grid-template-columns:auto minmax(0,1fr);align-items:center;gap:8px;flex-shrink:0}
.search-row label,.filter-row label{font-size:13px;line-height:1.4}.filter-row label{display:flex;align-items:center;gap:6px}
.search-row input{background:var(--paper);border:1px solid var(--edge);border-radius:7px;padding:7px 9px;color:var(--ink);min-width:0;width:100%;font:inherit}
.search-row input:focus{outline:2px solid var(--red);outline-offset:1px}
.filter-row{justify-content:space-between;flex-shrink:0}.count{color:var(--muted);font-size:12px}
ul{display:flex;flex-direction:column;gap:6px;overflow:auto;margin:0;padding:2px;list-style:none;min-height:0;flex:1}
li button{display:flex;flex-direction:column;white-space:normal;text-align:left;width:100%;min-width:0;padding:9px 11px;gap:5px;border-radius:8px;border:1px solid var(--edge);background:var(--paper);overflow-wrap:anywhere;color:var(--ink)}
li button:hover,li button[aria-current=true]{background:var(--tint);border-color:var(--red)}
li button:focus-visible{outline:2px solid var(--red);outline-offset:-2px}
.result-head strong{font-size:14px}.result-head small,.detail,.compat{font-size:12px;color:var(--muted);line-height:1.45}
.tag{font-size:11px;color:var(--red);background:var(--tint);border-radius:4px;padding:2px 5px}
.match-state{font-size:11px;font-weight:650;border-radius:4px;border:1px solid var(--edge);padding:2px 5px}
.match-state.mismatch{color:var(--red)}.match-state.match{color:var(--ink)}
.empty{padding:12px;overflow:auto;border:1px dashed var(--edge);border-radius:8px}
footer{border-top:1px solid var(--edge);padding-top:5px;flex-shrink:0}
@media(max-width:520px){.finder{padding:10px;gap:7px}.search-row{grid-template-columns:minmax(0,1fr);gap:4px}.filter-row label{font-size:12px}.result-head{line-height:1.3}li button{padding:7px}.finder footer p{font-size:12px}}
</style>
