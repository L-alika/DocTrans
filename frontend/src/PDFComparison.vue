<script setup lang="ts">
import {computed,nextTick,onBeforeUnmount,onMounted,ref,shallowRef} from 'vue'
import {desktop} from './bridge'
import {compareLabels,comparePercent,validComparisonPreview,validComparisonReport,type CompareGeometry,type ComparePreview,type CompareReport,type CompareRow} from './pdfComparison'

const props=defineProps<{id:number}>(), emit=defineEmits<{close:[]}>()
const api=desktop!
const dialog=ref<HTMLDialogElement>(), report=shallowRef<CompareReport>(), preview=shallowRef<ComparePreview>()
const selected=ref(0), rangeStart=ref<number|string>(1), onlyReview=ref(true), display=ref<'pair'|'diff'>('pair'),zoom=ref(1)
const busy=ref<'report'|'preview'|''>(''),status=ref(''),failure=ref(''),cancelling=ref(false)
let disposed=false,closing=false,revision=0,token='',lastVersion='',stopStep:(()=>void)|undefined
function newToken(){
 const b=crypto.getRandomValues(new Uint8Array(16));return Array.from(b,n=>n.toString(16).padStart(2,'0')).join('')
}
const rows=computed(()=>report.value?.Rows??[])
const filtered=computed(()=>rows.value.filter(x=>!onlyReview.value||x.Status!=='same'))
const row=computed(()=>rows.value.find(x=>x.Position===selected.value))
const selectedIndex=computed(()=>filtered.value.findIndex(x=>x.Position===selected.value))
const counts=computed(()=>({
 same:rows.value.filter(x=>x.Status==='same').length,
 changed:rows.value.filter(x=>x.Status==='different'||x.Status==='geometry').length,
 missing:rows.value.filter(x=>x.Status==='base-only'||x.Status==='candidate-only').length,
 uncertain:rows.value.filter(x=>x.Status==='limited'||x.Status==='error').length,
 withLimits:rows.value.filter(x=>x.Limited).length
}))
const limit=computed(()=>report.value?.TotalPositions??100000)
const rangeValid=computed(()=>Number.isInteger(Number(rangeStart.value))&&Number(rangeStart.value)>=1&&Number(rangeStart.value)<=limit.value)
function alive(g:number){return !disposed&&g===revision}
function clearRunning(){
 token='';busy.value='';cancelling.value=false
 if(closing&&!disposed)emit('close')
}
function resetPreview(){selected.value=0;preview.value=undefined;display.value='pair';zoom.value=1}
function safeMessage(e:unknown){return String(e||'本地视觉对比未完成')}
function begin(kind:'report'|'preview'){
 token=newToken();busy.value=kind;failure.value='';cancelling.value=false;return {g:++revision,id:token}
}
async function run(start=Number(rangeStart.value),fresh=false){
 if(busy.value||disposed||closing||!Number.isInteger(start)||start<1||start>limit.value)return
 if(fresh)lastVersion=''
 const expected=lastVersion
 const {g,id}=begin('report')
 report.value=undefined;resetPreview();status.value='正在读取两份 PDF…';rangeStart.value=start
 try{
  if(typeof api.RunPDFComparison!=='function')throw Error('本地组件版本不支持视觉对比，请使用配套版本')
  const result=await api.RunPDFComparison(props.id,start,expected,id)
  if(!alive(g)||closing)return
  if(!validComparisonReport(result,start,expected))throw Error('无法确认本段结果，请重新对比')
  report.value=result;lastVersion=result.Version
  onlyReview.value=result.Rows.some(x=>x.Status!=='same')
  status.value='本段已核对位置 '+result.Start+'–'+result.End+' / '+result.TotalPositions
 }catch(e){
  if(alive(g)){failure.value=safeMessage(e);status.value='';if(failure.value.includes('已改变')){lastVersion='';rangeStart.value=1}}
 }finally{if(alive(g))clearRunning()}
 if(alive(g)&&!closing&&report.value){
  const first=filtered.value[0]||rows.value[0]
  if(first)void showPosition(first.Position)
 }
}
async function showPosition(position:number){
 const current=report.value, item=rows.value.find(x=>x.Position===position)
 if(!current||!item||busy.value||closing||disposed)return
 selected.value=position;preview.value=undefined;zoom.value=1;display.value=item.Compared&&item.ChangedPixels?'diff':'pair'
 const {g,id}=begin('preview');status.value='正在读取第 '+position+' 个位置的本地预览…'
 try{
  if(typeof api.PreviewPDFComparison!=='function')throw Error('本地组件版本不支持预览')
  const p=await api.PreviewPDFComparison(props.id,position,current.Version,id)
  if(!alive(g)||closing)return
  if(report.value!==current||!validComparisonPreview(p,current,item))throw Error('预览与本段抽样结果不一致，请重新对比')
  preview.value=p;status.value=p.BasePNG||p.CandidatePNG?'第 '+position+' 个位置预览已就绪':'此位置无法生成可比预览，请查看说明'
 }catch(e){
  if(alive(g)){
   failure.value=safeMessage(e);status.value=''
   if(failure.value.includes('已改变')||failure.value.includes('不一致')){
    report.value=undefined;lastVersion='';resetPreview();rangeStart.value=1
   }
  }
 }finally{if(alive(g))clearRunning()}
}
function changeFilter(review:boolean){
 if(busy.value)return
 onlyReview.value=review
 if(!filtered.value.some(x=>x.Position===selected.value)){
  resetPreview()
  if(filtered.value[0])void showPosition(filtered.value[0].Position)
 }
}
function move(delta:number){
 const target=filtered.value[selectedIndex.value+delta]
 if(target)void showPosition(target.Position)
}
async function cancel(close=false){
 if(close)closing=true
 if(!busy.value){if(close&&!disposed)emit('close');return}
 if(cancelling.value)return
 const active=token
 cancelling.value=true;status.value=close?'正在取消并关闭…':'正在取消本次读取…'
 try{
  const accepted=typeof api.CancelPDFComparison==='function'&&await api.CancelPDFComparison(active)
  if(active===token&&!accepted){status.value='正在等待本次请求进入或结束，可再次尝试取消';cancelling.value=false}
 }catch(e){if(active===token){status.value='取消请求未确认，请等待当前读取结束';cancelling.value=false}}
}
function geometry(g:CompareGeometry|null){
 if(!g)return '未核对尺寸'
 return (g.WidthPt*25.4/72).toFixed(1)+' × '+(g.HeightPt*25.4/72).toFixed(1)+' mm · '+g.Rotation+'°'
}
function dataImage(s:string){return 'data:image/png;base64,'+s}
const imgStyle=computed(()=>zoom.value===1?{}:{width:(zoom.value*100)+'%',maxWidth:'none',maxHeight:'none'})
onMounted(async()=>{
 dialog.value?.showModal()
 stopStep=window.runtime?.EventsOn('pdf-compare-step',v=>{
  if(v?.Token===token&&busy.value==='report'&&!cancelling.value)status.value='正在比对第 '+v.Position+' / '+v.Total+' 个位置…'
 })
 await nextTick();void run(1,true)
})
onBeforeUnmount(()=>{
 disposed=true;++revision;stopStep?.()
 if(token&&typeof api.CancelPDFComparison==='function')void api.CancelPDFComparison(token).catch(()=>{})
 report.value=undefined;preview.value=undefined
})
</script>
<template>
<dialog ref="dialog" class="comparison" aria-label="PDF 视觉对比" @cancel.prevent="cancel(true)">
 <header class="compare-head">
  <div><h2>PDF 视觉对比</h2><p>清单第 1 份为基准，第 2 份为待核对。按相同页序位置比较，不自动对齐插页；不改动原件。</p></div>
  <button type="button" @click="cancel(true)" :disabled="closing&&cancelling">{{busy?'取消并关闭':'关闭'}}</button>
 </header>
 <p class="scope-note">仅比较内置 PDF 渲染器的静态可见抽样结果（同尺度、左上对齐，无隐含像素容差）。抽样未见变化不表示文字层、签名、附件、结构或文件字节相同。</p>
 <div class="range-bar">
  <label>本段起始页 <input aria-label="本段起始页" type="number" min="1" :max="limit" step="1" v-model="rangeStart" :disabled="!!busy"></label>
  <button type="button" :disabled="!!busy||!rangeValid" @click="run()">比对此段</button>
  <button v-if="report?.NextStart" type="button" :disabled="!!busy" @click="run(report.NextStart)">继续第 {{report.NextStart}} 页起</button>
  <button type="button" :disabled="!!busy" @click="run(1,true)">重新从第 1 页对比</button>
  <button v-if="busy" type="button" :disabled="cancelling" @click="cancel()">取消本次读取</button>
 </div>
 <p v-if="status" role="status" class="status-text">{{status}}</p>
 <p v-if="failure" role="alert" class="alert">{{failure}}</p>
 <section v-if="report" class="results" aria-label="本段对比结果">
  <div class="document-pair">
   <div><small>基准 PDF · {{report.BasePages}} 页</small><b>{{report.BaseName}}</b></div>
   <div><small>待核对 PDF · {{report.CandidatePages}} 页</small><b>{{report.CandidateName}}</b></div>
  </div>
  <div class="summary" aria-label="本段位置汇总">
   <span>位置 {{report.Start}}–{{report.End}} / {{report.TotalPositions}}</span>
   <span>抽样未见变化 {{counts.same}}</span><span>外观 / 页框差异 {{counts.changed}}</span>
   <span>仅一方有页 {{counts.missing}}</span><span>未完成 / 人工核对 {{counts.uncertain}}</span>
  </div>
  <p v-if="report.StopReason" class="scope-note">{{report.StopReason}}（第 {{report.NextStart}}–{{report.TotalPositions}} 个位置不在本段结果内）</p>
  <p v-if="counts.withLimits" class="scope-note">本段 {{counts.withLimits}} 个位置存在特殊外观或采样限制（可能与差异项重叠），请人工核对。</p>
  <ul v-if="report.Warnings?.length" class="scope-note"><li v-for="w in report.Warnings" :key="w">{{w}}</li></ul>
  <div class="navigation">
   <div class="toggle" role="group" aria-label="位置筛选">
    <button :aria-pressed="!onlyReview" :disabled="!!busy" @click="changeFilter(false)">全部位置</button>
    <button :aria-pressed="onlyReview" :disabled="!!busy" @click="changeFilter(true)">仅需复核</button>
   </div>
   <label class="positions">位置
    <select aria-label="选择对比位置" :value="selected||''" :disabled="!!busy||!filtered.length" @change="showPosition(Number(($event.target as HTMLSelectElement).value))">
     <option v-if="!filtered.length" value="">本筛选无位置</option>
     <option v-for="item in filtered" :key="item.Position" :value="item.Position">第 {{item.Position}} 页 · {{compareLabels[item.Status]}}</option>
    </select>
   </label>
   <button type="button" :disabled="!!busy||selectedIndex<=0" @click="move(-1)">上一位置</button>
   <button type="button" :disabled="!!busy||selectedIndex<0||selectedIndex>=filtered.length-1" @click="move(1)">下一位置</button>
  </div>
  <template v-if="row">
   <section class="row-receipt" :data-status="row.Status" aria-label="当前位置结果">
    <strong>第 {{row.Position}} 页 · {{compareLabels[row.Status]}}</strong>
    <span>{{comparePercent(row)}}{{row.Compared?' · 抽样 '+row.DPI+' DPI':''}}</span>
    <small v-if="row.Note">{{row.Note}}</small>
   </section>
   <p v-if="preview?.Row.Note&&preview.Row.Note!==row.Note" class="scope-note">{{preview.Row.Note}}</p>
   <div v-if="preview&&(preview.BasePNG||preview.CandidatePNG)" class="preview">
    <div class="preview-tools">
     <div class="toggle" role="group" aria-label="预览视图">
      <button :aria-pressed="display==='pair'" @click="display='pair';zoom=1">并排原样</button>
      <button :aria-pressed="display==='diff'" :disabled="!preview.DifferencePNG" @click="display='diff';zoom=1">突出差异</button>
     </div>
     <label>预览缩放 <select v-model.number="zoom"><option :value="1">适应窗口</option><option :value="1.5">放大 150%</option><option :value="2">放大 200%</option></select></label>
    </div>
    <div v-if="display==='pair'" class="pair">
     <figure>
      <figcaption>基准 PDF <small>{{geometry(row.Base)}}</small></figcaption>
      <div class="preview-scroll"><img v-if="preview.BasePNG" :src="dataImage(preview.BasePNG)" :style="imgStyle" alt="基准 PDF 当前页的静态抽样预览"><p v-else>此位置没有可用基准页预览</p></div>
     </figure>
     <figure>
      <figcaption>待核对 PDF <small>{{geometry(row.Candidate)}}</small></figcaption>
      <div class="preview-scroll"><img v-if="preview.CandidatePNG" :src="dataImage(preview.CandidatePNG)" :style="imgStyle" alt="待核对 PDF 当前页的静态抽样预览"><p v-else>此位置没有可用待核对页预览</p></div>
     </figure>
    </div>
    <figure v-else class="difference">
     <figcaption><i class="red-key" aria-hidden="true"></i>红色 = 抽样变化（包括一方纸幅外的区域）；浅灰背景为待核对页。按相同尺度左上对齐。</figcaption>
     <div class="preview-scroll"><img :src="dataImage(preview.DifferencePNG)" :style="imgStyle" alt="红色突出当前页可见抽样差异"></div>
    </figure>
    <small class="scope-note">预览长边不超过 {{preview.PreviewLongEdge}} 像素，为便于查看可能缩小；差异数量仍来自整页采样。极细变化可能漏检。</small>
   </div>
   <p v-else-if="!busy&&!failure" class="scope-note">此位置无需或无法成对渲染预览，详见上方说明。</p>
  </template>
  <p v-else-if="onlyReview&&!filtered.length">本段没有需复核的位置，可切换到全部位置查看抽样预览。</p>
 </section>
</dialog>
</template>
<style scoped>
.comparison{box-sizing:border-box;width:min(1160px,96vw);max-width:96vw;max-height:94vh;border:1px solid var(--edge);border-radius:15px;padding:clamp(12px,2vw,22px);color:var(--ink);background:var(--paper);font-size:14px;overflow:auto;margin:auto;text-align:left}
.comparison::backdrop{background:#15161a85}
.compare-head{display:flex;justify-content:space-between;align-items:flex-start;gap:14px}
.compare-head h2{font-size:19px;margin:0 0 5px}
.compare-head p,.scope-note,.status-text{font-size:13px;color:var(--muted);line-height:1.55;margin:5px 0;overflow-wrap:anywhere}
.scope-note ul{padding-left:20px}
.scope-note{padding:7px 0}
button,select,input{font:inherit;border:1px solid var(--edge);border-radius:7px;background:var(--paper);color:var(--ink);padding:6px 10px;max-width:100%}
button{cursor:pointer;min-height:33px}button:disabled{opacity:.5;cursor:default}
button:focus-visible,select:focus-visible,input:focus-visible{outline:2px solid var(--red);outline-offset:2px}
.range-bar,.navigation,.preview-tools,.summary,.toggle{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
.range-bar{padding:8px 0 10px;border-block:1px solid var(--edge)}
.range-bar label,.navigation label{display:flex;align-items:center;gap:6px}
.range-bar input{width:88px;min-width:0}
.alert{font-size:13px;background:var(--tint);border:1px solid var(--edge);padding:8px 10px;border-radius:8px;overflow-wrap:anywhere}
.document-pair,.pair{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px;margin-top:10px}
.document-pair>div{padding:9px 12px;border:1px solid var(--edge);border-radius:8px;min-width:0}
.document-pair small,.document-pair b{display:block;overflow-wrap:anywhere}.document-pair small{font-size:12px;color:var(--muted)}
.summary{margin:10px 0}.summary span{font-size:12px;border-radius:5px;background:var(--tint);padding:5px 7px}
.navigation{padding:10px 0;border-top:1px solid var(--edge)}.positions{flex:1 1 220px;min-width:0}.positions select{flex:1;min-width:0}
.toggle button[aria-pressed=true]{border-color:var(--red);color:var(--red);background:var(--tint);font-weight:650}
.row-receipt{display:flex;align-items:center;gap:6px 16px;flex-wrap:wrap;border:1px solid var(--edge);padding:9px 12px;border-radius:8px}
.row-receipt strong{font-size:14px}.row-receipt span,.row-receipt small{font-size:12px;color:var(--muted)}.row-receipt small{flex-basis:100%}
.row-receipt[data-status=different],.row-receipt[data-status=geometry],.row-receipt[data-status=error]{border-color:var(--red)}
.preview-tools{justify-content:space-between;margin-top:10px}
figure{min-width:0;margin:8px 0;border:1px solid var(--edge);border-radius:9px;overflow:hidden}
figcaption{padding:8px 9px;font-size:13px;border-bottom:1px solid var(--edge);font-weight:650}
figcaption small{display:block;color:var(--muted);font-size:12px;font-weight:400}
.preview-scroll{box-sizing:border-box;min-height:92px;max-height:48vh;overflow:auto;background:var(--tint);padding:8px;text-align:center}
.preview-scroll img{display:block;max-width:100%;max-height:43vh;height:auto;width:auto;margin:0 auto;background:white;object-fit:contain;box-shadow:0 0 2px #5556}
.preview-scroll p{color:var(--muted);font-size:13px}
.difference .preview-scroll{max-height:54vh}
.difference .preview-scroll img{max-height:49vh}
.red-key{display:inline-block;width:12px;height:12px;background:#dc1944;margin-right:5px;border-radius:2px}
@media(max-width:630px){.document-pair,.pair{grid-template-columns:1fr}.compare-head{flex-wrap:wrap}.positions{flex-basis:100%}.range-bar{gap:5px}.preview-scroll{max-height:55vh}}
</style>
