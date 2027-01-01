<script setup lang="ts">
import {computed,nextTick,onBeforeUnmount,onMounted,ref,shallowRef} from 'vue'
import {desktop} from './bridge'
import {validDeliveryReceipt,validDeliveryReview,type DeliveryReceipt,type DeliveryReview} from './taskDelivery'
const props=defineProps<{id:string}>(),emit=defineEmits<{close:[]}>(),api=desktop!
const dialog=ref<HTMLDialogElement>(),review=shallowRef<DeliveryReview>(),receipt=shallowRef<DeliveryReceipt>()
const busy=ref<'check'|'export'|''>(''),includePaths=ref(false),message=ref(''),error=ref(''),cancelling=ref(false)
let generation=0,token='',disposed=false,closing=false,cancelRequested=false
const ready=computed(()=>!!review.value&&!busy.value&&!receipt.value?.Path)
function newToken(){return Array.from(crypto.getRandomValues(new Uint8Array(16)),x=>x.toString(16).padStart(2,'0')).join('')}
function begin(kind:'check'|'export'){token=newToken();busy.value=kind;error.value='';cancelling.value=false;cancelRequested=false;return{g:++generation,id:token}}
function alive(g:number){return !disposed&&generation===g}
function end(){busy.value='';cancelling.value=false;token='';if(closing&&!disposed)emit('close')}
async function check(){
 if(busy.value||disposed||closing)return
 review.value=undefined;receipt.value=undefined
 const {g,id}=begin('check');message.value='正在按任务记录核对本机文件（只读），文件较多时请稍等…'
 try{
  if(typeof api.ReviewBatchDelivery!=='function')throw Error('本地组件版本不匹配，请使用配套版本')
  const r=await api.ReviewBatchDelivery(props.id,id)
  if(!alive(g)||closing)return
  if(!validDeliveryReview(r))throw Error('无法确认交付清单核对结果')
  review.value=r;message.value='仅核对当前记录及已有文件；原件未核对历史内容，产物字节一致也不代表内容合格。'
 }catch(e){if(alive(g)){error.value=String(e);message.value=''}}
 finally{if(alive(g))end()}
}
async function exportReport(){
 if(!ready.value||!review.value||closing||disposed)return
 const old=review.value,paths=includePaths.value,{g,id}=begin('export')
 message.value='选择清单保存位置后会再次核对任务和文件，核对结果变化时不会生成清单。'
 try{
  if(typeof api.ExportBatchDelivery!=='function')throw Error('本地组件版本不匹配，请使用配套版本')
  const r=await api.ExportBatchDelivery(props.id,old.Version,paths,id)
  if(!alive(g))return
  if(!validDeliveryReceipt(r,old))throw Error('无法确认导出回执，请核对所选目录')
  if(r.Cancelled){message.value='已取消保存，未生成清单。';return}
  receipt.value=r;review.value=r.Review;closing=false
  message.value=cancelRequested?'取消请求到达发布之后；清单已保存，原件及产物未改动。':'交付清单 CSV 已另存；未移动、覆盖或上传任何文件。'
 }catch(e){
  if(alive(g)){error.value=String(e);message.value=''
   if(error.value.includes('已改变')||error.value.includes('任务不存在')||error.value.includes('仍在执行')){review.value=undefined;receipt.value=undefined}
  }
 }finally{if(alive(g))end()}
}
async function cancel(close=false){
 if(close)closing=true
 if(!busy.value){if(close&&!disposed)emit('close');return}
 if(cancelling.value)return
 cancelRequested=true;cancelling.value=true;message.value='正在等待当前文件核对到安全边界…'
 const id=token
 try{
  const accepted=typeof api.CancelBatchDelivery==='function'&&await api.CancelBatchDelivery(id)
  if(token===id&&!accepted){cancelling.value=false;message.value='取消尚未确认，请等待当前操作结束。'}
 }catch{if(token===id){cancelling.value=false;message.value='取消尚未确认，请等待当前操作结束。'}}
}
onMounted(async()=>{dialog.value?.showModal();await nextTick();void check()})
onBeforeUnmount(()=>{disposed=true;++generation;if(token&&typeof api.CancelBatchDelivery==='function')void api.CancelBatchDelivery(token).catch(()=>{})})
</script>
<template>
<dialog ref="dialog" class="delivery" aria-label="核对并导出交付清单" @cancel.prevent="cancel(true)">
 <header><div><h2>核对并导出交付清单</h2><p>以本次核对结果另存 CSV，原件和已有产物始终保留。</p></div><button type="button" :disabled="closing&&cancelling" @click="cancel(true)">{{busy?'取消并关闭':'关闭'}}</button></header>
 <p v-if="message" role="status">{{message}}</p><p v-if="error" role="alert" class="alert">{{error}}</p>
 <template v-if="review">
  <p class="time">逐文件核对完成时间：{{review.CheckedAt}}</p>
  <div class="counts" aria-label="原件处理状态">
   <span><small>原件记录</small><b>{{review.Inputs}}</b></span>
   <span><small>处理完成记录</small><b>{{review.Succeeded}}</b></span>
   <span><small>失败</small><b>{{review.Failed}}</b></span>
   <span><small>未处理 / 处理中</small><b>{{review.Pending}} / {{review.Running}}</b></span>
   <span><small>无收益跳过</small><b>{{review.Skipped}}</b></span>
   <span><small>原件路径或大小待核对</small><b>{{review.SourceIssues}}</b></span>
  </div>
  <div class="counts" aria-label="产物记录核对结果">
   <span><small>明确产物路径记录</small><b>{{review.Products}}</b></span>
   <span><small>历史 SHA-256 一致</small><b>{{review.Matching}}</b></span>
   <span><small>缺失 / 已改变</small><b>{{review.Missing}} / {{review.Changed}}</b></span>
   <span><small>存在但无历史凭据</small><b>{{review.Unverified}}</b></span>
   <span><small>无法核实</small><b>{{review.Unknown}}</b></span>
   <span><small>历史明细未知的引用</small><b>{{review.Unresolved}}</b></span>
  </div>
  <p class="note">整批合并产物只记一次；拆分按实际记录的文件计。旧版目录不是历史产物明细，不会枚举其中其他文件。每次核对最多读取 2 GiB 产物字节，超出预算明确标记未核实。清单记录核对时状态，不保证文件之后仍不变。</p>
  <div v-if="review.Issues.length" class="issues"><b>请留意（最多显示 12 条；完整明细在 CSV）</b>
   <ul><li v-for="(issue,i) in review.Issues" :key="i"><strong>{{issue.Name}}</strong>：{{issue.State}}</li></ul>
  </div>
  <label class="ack"><input v-model="includePaths" type="checkbox" :disabled="!!busy||!!receipt?.Path">包含完整原件/产物路径和详细错误文本（可能暴露本机目录信息）。</label>
  <p class="note">默认只含文件名称、状态、通用失败原因、字节与校验摘要；名称仍可能敏感，请自行核对后分享。不会自动上传或发送清单。</p>
 </template>
 <section v-if="receipt?.Path" aria-label="交付清单保存回执" class="receipt">
  <b>已保存 {{receipt.Rows}} 行明细（不含标题）</b><p class="location">{{receipt.Path}}</p><p class="note">可选择并复制完整清单路径。</p>
 </section>
 <div class="actions">
  <button type="button" :disabled="!!busy" @click="check">重新核对</button>
  <button v-if="review&&!receipt?.Path" type="button" class="primary" :disabled="!ready" @click="exportReport">选择位置并导出 CSV</button>
  <button v-if="busy" type="button" :disabled="cancelling" @click="cancel()">取消本次操作</button>
 </div>
</dialog>
</template>
<style scoped>
.delivery{box-sizing:border-box;width:min(720px,94vw);max-width:94vw;max-height:92vh;overflow:auto;padding:clamp(14px,2vw,20px);border:1px solid var(--edge);border-radius:14px;background:var(--paper);color:var(--ink);font-size:14px;margin:auto;text-align:left}
.delivery::backdrop{background:#15161a85}header{display:flex;justify-content:space-between;gap:12px;align-items:flex-start}h2{margin:0 0 5px;font-size:18px}p{margin:6px 0;line-height:1.5;overflow-wrap:anywhere}.time,.note,small,header p{color:var(--muted);font-size:13px}
.counts{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:7px;margin:10px 0}.counts span{min-width:0;border:1px solid var(--edge);border-radius:8px;padding:8px;overflow-wrap:anywhere}.counts small,.counts b{display:block}
.alert,.issues,.receipt{border:1px solid var(--edge);border-radius:8px;padding:8px 10px;margin:10px 0;overflow-wrap:anywhere}.alert{border-color:var(--red);background:var(--tint)}.issues ul{padding-left:18px;margin:5px 0}.issues li{margin:4px 0}
.ack{display:flex;align-items:flex-start;gap:7px;padding:8px 0}.ack input{accent-color:var(--red)}
.actions{display:flex;gap:8px;flex-wrap:wrap;margin-top:10px}button{font:inherit;background:var(--paper);color:var(--ink);border:1px solid var(--edge);border-radius:7px;padding:6px 11px;min-height:34px;cursor:pointer}button.primary{background:var(--red);color:white;border-color:var(--red)}button:disabled{opacity:.5;cursor:default}button:focus-visible,input:focus-visible{outline:2px solid var(--red);outline-offset:2px}.location{user-select:text;overflow-wrap:anywhere}
@media(max-width:500px){.counts{grid-template-columns:repeat(2,minmax(0,1fr))}header{flex-wrap:wrap}}
</style>
