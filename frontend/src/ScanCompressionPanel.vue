<script setup lang="ts">
import { computed,nextTick,onBeforeUnmount,onMounted,ref,shallowRef,watch } from 'vue'
import {desktop} from './bridge'
import {dpiRange,scanBytes,scanProfiles,scanSavedPercent,validScanInfo,validScanResult,type ScanCompressionInfo,type ScanCompressionResult,type ScanCompressionProfile} from './scanCompression'
const props=defineProps<{id:number}>(),emit=defineEmits<{close:[]}>(),api=desktop!
const dialog=ref<HTMLDialogElement>(),info=shallowRef<ScanCompressionInfo>(),result=shallowRef<ScanCompressionResult>()
const busy=ref<'check'|'write'|''>(''),profile=ref<ScanCompressionProfile>('clear'),confirmed=ref(false),message=ref(''),failure=ref(''),cancelling=ref(false)
let token='',revision=0,disposed=false,closing=false,cancelRequested=false,stopStep:(()=>void)|undefined
const ready=computed(()=>!!info.value&&!busy.value&&confirmed.value&&!result.value?.Saved)
function newToken(){return Array.from(crypto.getRandomValues(new Uint8Array(16)),x=>x.toString(16).padStart(2,'0')).join('')}
function begin(kind:'check'|'write'){
 token=newToken();busy.value=kind;cancelling.value=false;cancelRequested=false;failure.value='';return {g:++revision,id:token}
}
function alive(g:number){return !disposed&&g===revision}
function end(){
 token='';busy.value='';cancelling.value=false
 if(closing&&!disposed)emit('close')
}
async function check(){
 if(busy.value||disposed||closing)return
 const {g,id}=begin('check');info.value=undefined;result.value=undefined;confirmed.value=false;message.value='正在核对是否为普通单图扫描 PDF…'
 try{
  if(typeof api.InspectScanCompression!=='function')throw Error('本地组件版本不匹配，请使用配套版本')
  const r=await api.InspectScanCompression(props.id,id)
  if(!alive(g)||closing)return
  if(!validScanInfo(r))throw Error('无法确认扫描 PDF 预检结果')
  info.value=r;message.value='普通扫描页结构已核对；实际生成时仍要完整解码及读回校验。'
 }catch(e){if(alive(g)){failure.value=String(e);message.value=''}}
 finally{if(alive(g))end()}
}
async function compress(){
 if(!ready.value||!info.value||closing||disposed)return
 const expected=info.value,quality=profile.value,{g,id}=begin('write')
 confirmed.value=false;result.value=undefined;message.value='请选择有损副本保存位置…'
 try{
  if(typeof api.CompressScanPDF!=='function')throw Error('本地组件版本不匹配，请使用配套版本')
  const r=await api.CompressScanPDF(props.id,expected.Version,quality,id)
  if(!alive(g))return
  if(!validScanResult(r,expected))throw Error('无法确认压缩回执，请核对所选保存位置。')
  result.value=r
  if(r.Saved){
   // An atomic publication may complete just before cancellation arrives.
   // Never hide a genuine saved receipt behind a "cancelled" closure.
   closing=false;message.value=cancelRequested?'取消请求到达发布之后；副本已保存，原件未改动。':'新副本已通过读回校验，请核对实际清晰度和颜色。'
  }else message.value=r.Cancelled?'已取消保存，未产生副本。':r.Message
 }catch(e){
  if(alive(g)){
   failure.value=String(e);message.value=''
   if(failure.value.includes('已改变')||failure.value.includes('版本')){info.value=undefined;confirmed.value=false}
  }
 }finally{if(alive(g))end()}
}
async function cancel(close=false){
 if(close)closing=true
 if(!busy.value){if(close&&!disposed)emit('close');return}
 if(cancelling.value)return
 cancelRequested=true;cancelling.value=true;message.value='正在等待当前检查或编码到安全边界…'
 const id=token
 try{const accepted=typeof api.CancelScanCompression==='function'&&await api.CancelScanCompression(id)
  if(token===id&&!accepted){cancelling.value=false;message.value='取消尚未确认，正在等待当前操作结束，可再次尝试取消。'}
 }catch{if(token===id){cancelling.value=false;message.value='取消尚未确认，请等待当前操作结束。'}}
}
watch(profile,()=>{confirmed.value=false;if(!result.value?.Saved)result.value=undefined})
onMounted(async()=>{
 dialog.value?.showModal()
 stopStep=window.runtime?.EventsOn('scan-compress-step',e=>{if(e?.Token===token&&busy.value&&!cancelling.value)message.value=e.Message})
 await nextTick();void check()
})
onBeforeUnmount(()=>{
 disposed=true;++revision;stopStep?.()
 if(token&&typeof api.CancelScanCompression==='function')void api.CancelScanCompression(token).catch(()=>{})
})
</script>
<template>
<dialog ref="dialog" class="scan-panel" aria-label="扫描图像压缩（有损）" @cancel.prevent="cancel(true)">
 <header><div><h2>扫描图像压缩（有损）</h2><p>适用于普通的单图扫描 PDF。保留原件，生成新副本；不会删除或覆盖文件。</p></div>
  <button type="button" :disabled="closing&&cancelling" @click="cancel(true)">{{busy?'取消并关闭':'关闭'}}</button></header>
 <p class="notice">默认的「压缩 PDF」仅优化结构。这里会改变扫描图像的像素或 JPEG 编码质量，文字层/OCR、签名、表单、附件、加密、特殊色彩及复杂图层不适用。需要保存原始档案品质时请选择结构优化或直接保留原件。</p>
 <p v-if="message" role="status" class="status">{{message}}</p>
 <p v-if="failure" role="alert" class="alert">{{failure}}</p>
 <div v-if="info" class="source" aria-label="扫描预检摘要">
  <span><small>原件大小</small><b>{{scanBytes(info.SourceBytes)}}</b></span>
  <span><small>物理页数 / 图像数</small><b>{{info.Pages}} 页 / {{info.Images}} 幅</b></span>
  <span><small>原图版面有效 DPI（较低轴）</small><b>{{dpiRange(info.MinDPI,info.MaxDPI)}}</b></span>
 </div>
 <fieldset v-if="info" :disabled="!!busy||!!result?.Saved">
  <legend>副本质量</legend>
  <label v-for="opt in scanProfiles" :key="opt.id" class="choice" :class="{current:profile===opt.id}">
   <input type="radio" name="scan-profile" :value="opt.id" v-model="profile">
   <span><b>{{opt.name}} · {{opt.dpi}} DPI / JPEG {{opt.quality}}</b><small>{{opt.detail}}</small></span>
  </label>
  <p class="note">目标 DPI 以图像实际放置尺度较低轴为参考；不放大低清图片、保持原图比例。JPEG 数值不是清晰度百分比。每幅图仅在编码有实质收益时替换，不保证目标文件大小。</p>
  <label class="ack"><input type="checkbox" v-model="confirmed">我确认需要有损压缩副本，已知清晰度和颜色可能发生变化。</label>
 </fieldset>
 <div class="actions">
  <button type="button" :disabled="!!busy" @click="check()">重新检查原件</button>
  <button v-if="info&&!result?.Saved" class="primary" type="button" :disabled="!ready" @click="compress()">选择保存位置并压缩</button>
  <button v-if="busy" type="button" :disabled="cancelling" @click="cancel()">取消本次操作</button>
 </div>
 <section v-if="result&&!result.Cancelled" class="receipt" aria-label="扫描压缩结果">
  <strong>{{result.Saved?'已生成有损压缩副本':'未生成副本'}}</strong>
  <div class="source size-summary">
   <span><small>原件</small><b>{{scanBytes(result.SourceBytes)}}</b></span>
   <span><small>{{result.Saved?'实际新文件':result.MeasuredCandidate?'临时候选（未保留）':'无候选文件'}}</small><b>{{result.MeasuredCandidate?scanBytes(result.OutputBytes):'—'}}</b></span>
   <span><small>实际节省</small><b>{{scanSavedPercent(result)}}</b></span>
  </div>
  <p v-if="result.Saved">保留 {{result.Pages}} 页 · 仅替换 {{result.ChangedImages}} 幅有收益的扫描图（涉及 {{result.ChangedPages}} 页）。</p>
  <p v-if="result.Saved">新版面有效 DPI（较低轴）：{{dpiRange(result.AfterMinDPI,result.AfterMaxDPI)}}</p>
  <p v-if="result.Saved" class="location">文件夹：{{result.Dir}}<br>文件名：{{result.FileName}}</p>
  <p>{{result.Message}}</p>
 </section>
</dialog>
</template>
<style scoped>
.scan-panel{box-sizing:border-box;width:min(680px,94vw);max-width:94vw;max-height:92vh;overflow:auto;padding:clamp(14px,2vw,20px);border:1px solid var(--edge);border-radius:14px;background:var(--paper);color:var(--ink);font-size:14px;margin:auto;text-align:left}
.scan-panel::backdrop{background:#15161a85}
header{display:flex;justify-content:space-between;gap:12px;align-items:flex-start}h2{margin:0 0 5px;font-size:18px}p{margin:6px 0;line-height:1.5;overflow-wrap:anywhere}
header p,.note,.status,small{color:var(--muted);font-size:13px}
.notice,.alert{background:var(--tint);border:1px solid var(--edge);border-radius:8px;padding:9px 10px;font-size:13px}
.alert{border-color:var(--red)}
.source{display:grid;grid-template-columns:1fr 1fr 1.3fr;gap:8px;margin:10px 0}.source span{padding:9px;border:1px solid var(--edge);border-radius:8px;min-width:0;overflow-wrap:anywhere}.source small,.source b{display:block}
fieldset{padding:8px 0;margin:0;border:0}legend{font-weight:650;margin-bottom:4px}
.choice{display:flex;align-items:center;gap:9px;border:1px solid var(--edge);border-radius:8px;padding:8px;margin:5px 0;cursor:pointer}.choice.current{background:var(--tint);border-color:var(--red)}.choice small{display:block;margin-top:3px}
input{accent-color:var(--red)}
.ack{display:flex;gap:7px;align-items:flex-start;padding:8px 0}
.actions{display:flex;gap:8px;flex-wrap:wrap;margin-top:9px}
button{font:inherit;background:var(--paper);color:var(--ink);border:1px solid var(--edge);border-radius:7px;padding:6px 11px;min-height:34px;cursor:pointer}
button.primary{color:white;background:var(--red);border-color:var(--red)}button:disabled{opacity:.5;cursor:default}button:focus-visible,input:focus-visible{outline:2px solid var(--red);outline-offset:2px}
.receipt{margin-top:12px;padding:10px 12px;border:1px solid var(--edge);border-radius:9px;overflow-wrap:anywhere}.location{user-select:text;color:var(--muted)}
@media(max-width:550px){.source{grid-template-columns:1fr 1fr}.source span:last-child{grid-column:1/-1}header{flex-wrap:wrap}}
</style>
