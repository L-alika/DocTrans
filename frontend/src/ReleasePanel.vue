<script setup lang="ts">
import {onMounted,ref,computed} from 'vue'
import RuntimeHealthPanel from './RuntimeHealthPanel.vue'
import {desktop,type LicenseStatus,type UpdateInfo,type LegacyCandidate,type MigrationReport} from './bridge'
const api=desktop!
const emit=defineEmits<{'health-checking':[value:boolean]}>()
const note=ref(''), busy=ref(false),healthChecking=ref(false)
const disabled=computed(()=>busy.value||healthChecking.value)
function healthState(value:boolean){healthChecking.value=value;emit('health-checking',value)}
const license=ref<LicenseStatus|null>(null)
const code=ref('')
const updateUrl=ref('')
const update=ref<UpdateInfo|null>(null)
const candidates=ref<LegacyCandidate[]>([])
const migration=ref<MigrationReport|null>(null)
const stateLabels:Record<string,string>={'licensed':'已授权','trial':'试用中','expired':'授权已到期','unlicensed':'未授权','invalid':'授权无效','no-key':'未配置正式公钥（功能不受限）'}
const actionLabels:Record<string,string>={'copied':'已复制','would-copy':'将复制','skipped-exists':'跳过（新位置已有，未覆盖）','skipped-same':'跳过（内容相同）','error':'失败'}
function fail(e:unknown){note.value=String(e)}
async function load(){
 try{license.value=await api.LicenseStatus()}catch(e){fail(e)}
 try{updateUrl.value=(await api.UpdateConfig()).ManifestURL}catch(e){fail(e)}
 try{candidates.value=await api.LegacyCandidates()||[]}catch(e){fail(e)}
}
async function copyMachine(){
 if(!license.value)return
 try{await navigator.clipboard.writeText(license.value.MachineCode);note.value='机器码已复制，把它发给管理员获取授权码'}
 catch{note.value='复制失败，请手动选中机器码复制'}
}
async function activate(){
 if(!code.value.trim()){note.value='请先粘贴授权码';return}
 busy.value=true
 try{license.value=await api.ActivateLicense(code.value);code.value='';note.value=license.value.Message}
 catch(e){fail(e)}finally{busy.value=false}
}
async function importFile(){
 busy.value=true
 try{license.value=await api.ImportLicenseFile();note.value=license.value.Message}
 catch(e){fail(e)}finally{busy.value=false}
}
async function deactivate(){
 busy.value=true
 try{license.value=await api.DeactivateLicense();note.value='已解绑本机授权，数据保留'}
 catch(e){fail(e)}finally{busy.value=false}
}
async function saveUpdateUrl(){
 busy.value=true
 try{await api.SaveUpdateConfig({ManifestURL:updateUrl.value.trim()});note.value='更新源已保存'}
 catch(e){fail(e)}finally{busy.value=false}
}
async function checkUpdate(){
 busy.value=true;update.value=null
 try{
  await api.SaveUpdateConfig({ManifestURL:updateUrl.value.trim()})
  update.value=await api.CheckUpdate();note.value=update.value.Message
 }catch(e){fail(e)}finally{busy.value=false}
}
async function downloadUpdate(){
 busy.value=true
 try{
  const path=await api.DownloadUpdate()
  if(path)note.value='更新安装包已下载并通过 SHA256 校验：'+path+'。请退出程序后手动运行它安装（不会自动安装）。'
 }catch(e){fail(e)}finally{busy.value=false}
}
async function migrate(source:string,dryRun:boolean){
 if(!dryRun&&(!migration.value?.DryRun||migration.value.SourceRoot!==source||migration.value.Errors)){note.value='请先预览同一目录并处理错误';return}
 busy.value=true
 if(dryRun)migration.value=null
 try{migration.value=await api.MigrateLegacy(source,dryRun);note.value=migration.value.Message;await load()}
 catch(e){fail(e)}finally{busy.value=false}
}
onMounted(load)
</script>
<template>
<div class="release">
<RuntimeHealthPanel :disabled="busy" @checking="healthState"/>
<p v-if="note" role="status" class="path">{{note}}</p>
<section>
<h3>授权</h3>
<template v-if="license">
<p><b>{{stateLabels[license.State]||license.State}}</b> · 版本 {{license.Version}}<span v-if="license.ExpiresAt"> · 到期 {{license.ExpiresAt}}</span></p>
<p class="hint">{{license.Message}}</p>
<p>机器码 <code class="machine">{{license.MachineCode}}</code>
<button @click="copyMachine">复制机器码</button>
<span v-if="license.MacAddress" class="hint">本机 MAC {{license.MacAddress}}（旧版按 MAC 发的码同样可激活）</span></p>
<p v-if="license.Features&&license.Features.length" class="hint">功能范围：{{license.Features.join('、')}}</p>
</template>
<textarea v-model="code" rows="3" placeholder="粘贴管理员发给你的授权码（V2. 开头，整段粘贴）" :disabled="disabled"></textarea>
<div class="actions">
<button class="primary" :disabled="disabled" @click="activate">激活</button>
<button :disabled="disabled" @click="importFile">从授权文件导入</button>
<button :disabled="disabled" @click="deactivate">解绑本机授权</button>
</div>
<p class="hint">试用期 30 天功能不受限；试用结束后新的批量转换需要授权，已有数据、著录与检索始终可用，不会锁死数据。</p>
</section>
<section>
<h3>检查更新</h3>
<label class="url">更新源（update.json 的 HTTPS 地址，发布方提供）
<input v-model="updateUrl" placeholder="https://…/update.json" :disabled="disabled"></label>
<div class="actions">
<button :disabled="disabled" @click="saveUpdateUrl">保存更新源</button>
<button class="primary" :disabled="disabled" @click="checkUpdate">检查更新</button>
<button v-if="update&&update.HasUpdate" :disabled="disabled" @click="downloadUpdate">下载 {{update.LatestVersion}} 安装包</button>
</div>
<template v-if="update">
<p>{{update.Message}}</p>
<p v-if="update.Notes" class="hint">{{update.Notes}}</p>
<p v-if="update.HasUpdate" class="hint">SHA256：<code>{{update.SHA256}}</code>（下载时自动校验，不符会删除文件；不会静默安装）</p>
</template>
</section>
<section>
<h3>旧版数据迁移</h3>
<p class="hint">把旧版（Java/Electron）的授权、模板、著录与配置复制到新版数据目录。不覆盖新版已有数据，不修改或删除旧版数据。</p>
<template v-if="candidates.length">
<div v-for="c in candidates" :key="c.Path" class="candidate">
<span><code>{{c.Path}}</code><small>{{c.Found.join('、')}}</small></span>
<button :disabled="disabled" @click="migrate(c.Path,true)">预览</button>

</div>
</template>
<p v-else class="hint">未自动探测到旧版数据目录，可手动选择旧安装目录的 data 文件夹或用户目录下的 .pdfutil。</p>
<div class="actions">
<button :disabled="disabled" @click="migrate('',true)">选择旧版目录预览</button>
<button :disabled="disabled" @click="migrate('',false)">选择旧版目录迁移</button>
</div>
<template v-if="migration&&migration.Entries&&migration.Entries.length">
<p>{{migration.Message}}</p>
<div class="list">
<div v-for="(e,i) in migration.Entries" :key="i">
<small>{{actionLabels[e.Action]||e.Action}}</small>
<span :title="e.Source+' → '+e.Dest">{{e.Dest}}</span>{{e.Note}}
</div>
</div>
</template>
</section>
</div>
</template>
<style scoped>
.release{margin-top:16px;text-align:left;font-size:13px}
.release section{border-top:1px solid var(--border,#ddd);padding:14px 0}
.release h3{margin:0 0 8px;font-size:15px}
.release textarea{width:100%;box-sizing:border-box;padding:8px;border:1px solid var(--border,#ccc);border-radius:8px;background:transparent;color:var(--ink);font-family:monospace}
.machine{font-size:15px;font-weight:700;user-select:text}
.url{display:flex;flex-direction:column;gap:4px;color:var(--muted)}
.url input{min-height:36px;padding:0 8px;border:1px solid var(--border,#ccc);border-radius:8px;background:transparent;color:var(--ink)}
.candidate{display:flex;gap:10px;align-items:center;margin:8px 0}
.candidate span{flex:1;overflow-wrap:anywhere}
.candidate small{display:block;color:var(--muted)}
.list{max-height:26vh;overflow:auto}
.list div{padding:3px 0;overflow-wrap:anywhere}
.list small{color:var(--red);margin-right:8px}
</style>
