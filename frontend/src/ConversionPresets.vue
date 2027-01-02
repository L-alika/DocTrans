<script setup lang="ts">
import {computed, ref, watch} from 'vue'
import {desktop,type PresetOptions,type PresetShelf,type PresetAction,type ConversionPreset} from './bridge'
import {tools} from './conversionDesk'

const props=defineProps<{draft:PresetOptions|null;invalidDraft?:boolean;busy:boolean}>()
const emit=defineEmits<{apply:[p:ConversionPreset]}>()
const shelf=ref<PresetShelf|null>(null), selection=ref(''), name=ref('')
const waiting=ref(false), feedback=ref(''), problem=ref('')
const chosen=computed(()=>shelf.value?.items.find(p=>p.name===selection.value))
const locked=computed(()=>waiting.value || props.busy)
const canEdit=computed(()=>!locked.value && shelf.value?.state==='ready')
const ask=ref<''|'replace'|'remove'|'recover'>('')
const title=(tool:string)=>tools.find(t=>t.id===tool)?.title || tool
watch([selection,()=>props.draft],()=>{ask.value=''})
function accept(value:PresetShelf){
  shelf.value=value
  if(!value.items.some(p=>p.name===selection.value))selection.value=''
}
async function refresh() {
  if(waiting.value)return
  ask.value='';waiting.value=true;problem.value='';feedback.value=''
  // Never keep actionable stale entries after a failed read.
  try {accept(await desktop!.ConversionPresets())}
  catch(e){shelf.value=null;problem.value=String(e)}
  finally{waiting.value=false}
}
function toggle(event:Event){if((event.target as HTMLDetailsElement).open)void refresh();else ask.value=''}
function useSelected(){
  if(locked.value||!chosen.value)return
  emit('apply',chosen.value);ask.value='';problem.value=''
  feedback.value='已套用「'+chosen.value.name+'」。文件未变更，请检查参数后再开始。'
}
async function mutate(action:PresetAction){
  const current=shelf.value
  if(locked.value||!current|| (action!=='create' && action!==ask.value))return
  let payload:ConversionPreset|{name:string}={name:''}
  if(action==='create'||action==='replace'){
    if(!canEdit.value || !props.draft)return
    const n=action==='create'?name.value.trim():chosen.value?.name
    if(!n)return
    payload={...props.draft,name:n}
  }else if(action==='remove'){
    if(!canEdit.value||!chosen.value)return
    payload={name:chosen.value.name}
  }else if(current.state==='ready')return
  waiting.value=true;problem.value='';feedback.value='';ask.value=''
  try{
    const next=await desktop!.ChangeConversionPreset(action,current.revision,payload)
    accept(next)
    if(action==='create'||action==='replace'){
      selection.value=next.items.find(p=>p.name===payload.name.normalize('NFC'))?.name||''
      if(action==='create')name.value=''
      feedback.value='已保存「'+selection.value+'」。'
    }else feedback.value=action==='remove'?'已移除方案，文件和已有任务未变更。':'方案列表已恢复。'
  }catch(e){problem.value=String(e)}
  finally{waiting.value=false}
}
</script>
<template>
<details class="presets" @toggle="toggle">
  <summary>我的转换方案</summary>
  <div class="shelf">
    <p>保存常用工具和参数，下批文件可直接套用。方案仅存在本机，不保存文件或目录。</p>
    <p v-if="shelf?.state==='backup'" class="warn">方案文件无法读取。下方是上次修改前的备份，可先套用；恢复后才能编辑。</p>
    <p v-else-if="shelf?.state==='damaged'" class="warn">方案文件无法读取，也没有可用备份。可保留原记录，重新建立空列表。</p>
    <div v-if="shelf && shelf.state!=='ready'">
      <button :disabled="locked" @click="ask='recover'">{{shelf.state==='backup'?'从备份恢复':'重建空列表'}}</button>
    </div>
    <div v-if="shelf?.items.length" class="preset-row">
      <label>已存方案<select v-model="selection" :disabled="locked">
        <option value="">选择方案</option>
        <option v-for="p in shelf.items" :key="p.name" :value="p.name">{{p.name}} · {{title(p.tool)}}</option>
      </select></label>
      <button :disabled="locked||!chosen" @click="useSelected">套用方案</button>
      <button v-if="chosen && canEdit && draft" @click="ask='replace'">用当前参数替换</button>
      <button v-if="chosen && canEdit" @click="ask='remove'">移除方案</button>
    </div>
    <p v-else-if="shelf?.state==='ready'">尚无已存方案。</p>
    <div v-if="ask" class="confirm" role="group" aria-label="确认方案操作">
      <span>{{ask==='recover'?'保留无法读取的原记录，并'+(shelf?.state==='backup'?'恢复备份？':'重建空列表？'):ask==='remove'?'移除「'+selection+'」？不删除文件或已有任务。':'将「'+selection+'」替换为当前的「'+title(draft?.tool||'')+'」参数？'}}</span>
      <button :disabled="locked" @click="mutate(ask || 'create')">{{ask==='recover'?'确认恢复':ask==='remove'?'确认移除':'确认替换'}}</button>
      <button :disabled="locked" @click="ask=''">取消</button>
    </div>
    <div v-if="shelf?.state==='ready' && draft" class="preset-row">
      <label>新方案名称<input v-model="name" maxlength="96" placeholder="例如：归档扫描件" :disabled="locked" @keydown.enter.prevent="!$event.isComposing && mutate('create')"></label>
      <button :disabled="locked||!name.trim()" @click="mutate('create')">保存为新方案</button>
    </div>
    <p v-else-if="shelf?.state==='ready'">{{invalidDraft?'修正当前参数后即可保存方案。':'选择有可调参数的处理方式后，可以保存新方案。'}}</p>
    <p v-if="feedback" role="status">{{feedback}}</p>
    <div v-if="problem" class="warn" role="alert">{{problem}} <button :disabled="locked" @click="refresh">刷新方案</button></div>
  </div>
</details>
</template>
<style scoped>
.presets{margin-block:6px 10px;min-width:0}.presets>summary{width:fit-content;cursor:pointer;color:var(--muted);font-size:14px}.shelf{display:grid;gap:9px;padding:10px 0;min-width:0}.shelf p{margin:0;color:var(--muted);font-size:13px;line-height:1.55}.preset-row,.confirm{display:flex;align-items:center;flex-wrap:wrap;gap:7px 10px}.preset-row label{display:flex;align-items:center;flex-wrap:wrap;gap:6px;min-width:0;max-width:100%;font-size:14px}.preset-row select,.preset-row input{min-width:0;max-width:min(25em,100%)}.confirm,.shelf .warn{padding:8px;border:1px solid var(--edge);border-radius:7px;overflow-wrap:anywhere}.confirm{font-size:14px}
</style>
