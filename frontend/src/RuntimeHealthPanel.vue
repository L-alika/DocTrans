<script setup lang="ts">
import {onBeforeUnmount,onMounted,ref} from 'vue'
import {desktop,type RuntimeDiagnosis} from './bridge'
const props=defineProps<{disabled?:boolean}>(),emit=defineEmits<{'checking':[value:boolean]}>()
const report=ref<RuntimeDiagnosis|null>(null),checking=ref(false),probing=ref(false),stopping=ref(false)
const message=ref(''),problem=ref('')
let alive=true,token='',revision=0
const badges:Record<string,string>={files:'文件检查通过',verified:'本机自检通过',missing:'组件缺失或损坏',failed:'自检未通过',unverified:'尚未验证'}
async function inspect(full:boolean){
 if(checking.value||props.disabled)return
 const n=++revision;checking.value=true;probing.value=full;stopping.value=false;problem.value='';message.value='';report.value=null
 token=full?(globalThis.crypto?.randomUUID?.()||Date.now().toString(36)+'-'+Math.random().toString(36).slice(2)):''
 emit('checking',true)
 try{
   const r=await desktop!.RuntimeDiagnostics(full,token)
   if(!alive||n!==revision)return
   if(r.Cancelled){message.value='本次自检已取消，未确认组件就绪。';return}
   if(!r.Components||r.Components.length!==3||new Set(r.Components.map(x=>x.ID)).size!==3){throw Error('组件状态回执不完整，请重新检查')}
   report.value=r
 }catch(e){if(alive&&n===revision)problem.value=String(e)}
 finally{if(alive&&n===revision){checking.value=false;probing.value=false;stopping.value=false;token='';emit('checking',false)}}
}
async function cancel(){
 if(!checking.value||!probing.value||!token||stopping.value)return
 stopping.value=true
 try{
  if(await desktop!.CancelRuntimeDiagnostics(token))message.value='正在取消本机自检，等待进程退出…'
  else {message.value='取消尚未确认；请再试一次或等待检查回执。';stopping.value=false}
 }catch(e){problem.value='未能确认取消：'+String(e);stopping.value=false}
}
onMounted(()=>void inspect(false))
onBeforeUnmount(()=>{alive=false;++revision;if(token&&probing.value)void desktop?.CancelRuntimeDiagnostics(token).catch(()=>{});emit('checking',false)})
</script>
<template>
<section class="runtime-health" aria-labelledby="runtime-title">
 <div class="head"><div><h3 id="runtime-title">离线组件自检</h3><p>核对 OCR、Office 和界面组件的本机来源及可用线索。</p></div></div>
 <p class="hint">文件检查不启动组件。运行自检会在本机尝试加载 OCR 引擎及查询 LibreOffice 版本，不识别或转换用户文档，不联网下载、不安装、不修改 PATH。</p>
 <div class="buttons">
  <button :disabled="checking||disabled" @click="inspect(false)">刷新文件检查</button>
  <button class="primary" :disabled="checking||disabled" @click="inspect(true)">运行组件自检</button>
  <button v-if="checking&&probing" :disabled="stopping" @click="cancel">取消自检</button>
 </div>
 <p v-if="checking" role="status">{{message||(probing?'正在本机验证组件（OCR 初始化最多 90 秒）…':'正在检查随包文件…')}}</p>
 <p v-else-if="message" role="status">{{message}}</p>
 <p v-if="problem" role="alert" class="problem">{{problem}}</p>
 <div v-if="report" class="cards">
  <article v-for="c in report.Components" :key="c.ID" class="card">
   <div class="component"><b>{{c.Title}}</b><span :class="{problem:['failed','missing'].includes(c.State)}" class="chip">{{badges[c.State]||'状态未核实'}}</span></div>
   <p class="source">来源：{{c.Source}}</p>
   <p class="summary">{{c.Message}}</p>
   <details v-if="c.Details?.length"><summary>核对位置和文件</summary><ul><li v-for="s in c.Details" :key="s">{{s}}</li></ul></details>
  </article>
 </div>
 <p class="hint boundary">{{report?.Notice||'自检结果不是正式安装包的干净 Windows 离线验收；如缺少或损坏组件，请用完整档通程序包修复。'}}</p>
</section>
</template>
<style scoped>
.runtime-health{min-width:0}.head h3{margin:0;font-size:15px}.head p,.runtime-health p{font-size:13px;line-height:1.55;margin:5px 0;overflow-wrap:anywhere}
.buttons,.component{display:flex;align-items:center;flex-wrap:wrap;gap:7px 10px}.buttons{margin:10px 0}
.cards{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:9px;margin:8px 0}.card{border:1px solid var(--edge);border-radius:9px;padding:9px;min-width:0}.component b{font-size:14px}.chip{border:1px solid var(--edge);border-radius:5px;padding:2px 6px;font-size:12px}.problem{color:var(--red)}.source{color:var(--muted)}
details{font-size:12px;overflow-wrap:anywhere;margin-top:7px;color:var(--muted)}summary{cursor:pointer}ul{margin:6px 0;padding-left:16px}.boundary{padding:7px;border-radius:6px;background:var(--tint);color:var(--ink)}
@media(max-width:880px){.cards{grid-template-columns:repeat(2,minmax(0,1fr))}}@media(max-width:570px){.cards{grid-template-columns:1fr}.card{padding:7px}}
</style>
