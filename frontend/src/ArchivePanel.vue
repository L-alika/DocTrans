<script setup lang="ts">
import {computed, onMounted, ref} from 'vue'
import {desktop, type MetaTemplate, type MetaRecord, type ArchiveRule} from './bridge'
const props = defineProps<{taskId:number; taskReady:boolean; busy:boolean}>()
const emit = defineEmits<{(e:'busy', v:boolean):void}>()
const api = desktop!
const note = ref(''), result = ref(''), issues = ref<string[]>([])
const perIssuePage = 20
const issuePage = ref(0)
const pageIssues = computed(()=>issues.value.slice(issuePage.value*perIssuePage,(issuePage.value+1)*perIssuePage))
function setIssues(list: string[] | null | undefined) { issuePage.value=0;issues.value=list||[] }
const templates = ref<MetaTemplate[]>([]), templateId = ref('')
const editing = ref<MetaTemplate|null>(null)
const records = ref<MetaRecord[]>([]), recordId = ref('')
const common = ref<Record<string,string>>({})
const pattern = ref('{quanzongHao}-{muluHao}-{anjuanHao}-{jianHao}')
const overwrite = ref(false)
const rule = ref<ArchiveRule|null>(null), ruleCount = ref(10)
const preview = ref<{Numbers:string[];Paths:string[]}|null>(null)
const template = computed(()=>templates.value.find(t=>t.id===templateId.value))
const record = computed(()=>records.value.find(r=>r.docId===recordId.value))
function fail(e:unknown){note.value=String(e)}
async function run<T>(fn:()=>Promise<T>):Promise<T|undefined>{
  emit('busy',true); note.value=''
  try{return await fn()}catch(e){fail(e)}finally{emit('busy',false)}
}
async function loadTemplates(select?:string){
  templates.value = await api.ArchiveTemplates()
  templateId.value = select || (templates.value.some(t=>t.id===templateId.value)
    ? templateId.value : templates.value[0]?.id || '')
  editing.value = template.value ? JSON.parse(JSON.stringify(template.value)) : null
  await loadRecords()
}
async function loadRecords(){
  records.value = templateId.value ? await api.ArchiveRecords(templateId.value) : []
  if(!records.value.some(r=>r.docId===recordId.value)) recordId.value=''
}
async function switchTemplate(){setIssues([]);result.value='';editing.value=template.value?JSON.parse(JSON.stringify(template.value)):null;common.value={};await run(loadRecords)}
async function saveTemplate(){
  if(!editing.value)return
  const saved = await run(()=>api.SaveArchiveTemplate(JSON.parse(JSON.stringify(editing.value))))
  if(saved){result.value='模板已保存：'+saved.name;await run(()=>loadTemplates(saved.id))}
}
function newTemplate(copy:boolean){
  const base = copy && editing.value ? JSON.parse(JSON.stringify(editing.value))
    : {fields:[{key:'title',label:'题名',type:'TEXT',required:true},
               {key:'danghao',label:'档号',type:'TEXT',required:true}]}
  editing.value = {...base,id:'',builtin:false,name:(base.name||'新模板')+(copy?'（副本）':'')}
}
async function deleteTemplate(){
  if(!template.value||template.value.builtin)return
  await run(async()=>{await api.DeleteArchiveTemplate(templateId.value);result.value='模板已删除';await loadTemplates()})
}
function addField(){editing.value?.fields.push({key:'field'+(editing.value.fields.length+1),label:'新字段',type:'TEXT',required:false})}
function fieldOptions(f:{options?:string[]}):string{return (f.options||[]).join('，')}
function setFieldOptions(f:{options?:string[]},v:string){f.options=v.split(/[，,]/).map(x=>x.trim()).filter(Boolean)}
async function apply(){
  const r = await run(()=>api.ApplyMetadata(props.taskId,templateId.value,{...common.value},pattern.value,overwrite.value))
  if(r){result.value=r.Message;setIssues([...(r.Skipped||[]),
    ...(r.Issues||[]).map(i=>i.FileName+' '+i.Label+'：'+i.Message)]);await run(loadRecords)}
}
async function saveRecord(){
  if(!record.value)return
  const rec = record.value
  await run(async()=>{await api.SaveArchiveRecord(rec.docId,rec.fileName,templateId.value,{...rec.values});
    result.value='著录已保存：'+rec.fileName;await loadRecords()})
}
async function deleteRecord(){
  if(!record.value)return
  await run(async()=>{await api.DeleteArchiveRecord(recordId.value);result.value='著录记录已删除';await loadRecords()})
}
async function validate(){
  const list = await run(()=>api.ValidateArchive(templateId.value))
  if(list!==undefined){setIssues((list||[]).map(i=>i.FileName+' '+i.Label+'：'+i.Message))
    result.value=issues.value.length?'校验发现 '+issues.value.length+' 个问题':'校验通过，无问题'}
}
async function exportCatalog(format:string){
  const r = await run(()=>api.ExportCatalog(templateId.value,format))
  if(r?.Dir)result.value=r.Message+' · '+r.Dir
}
async function importCatalog(){
  const r = await run(()=>api.ImportCatalog(props.taskReady?props.taskId:0,templateId.value))
  if(r && (r.Message || r.Matched || r.Created || r.Issues?.length)){result.value=r.Message;setIssues(r.Issues);await run(loadRecords)}
}
async function previewRule(){
  if(!rule.value)return
  const p = await run(()=>api.PreviewArchiveNumbers(JSON.parse(JSON.stringify(rule.value)),ruleCount.value))
  if(p)preview.value=p
}
async function createFolders(){
  if(!rule.value)return
  const r = await run(()=>api.CreateArchiveFolders(JSON.parse(JSON.stringify(rule.value)),ruleCount.value))
  if(r?.Dir)result.value=r.Message+' · '+r.Dir
}
function addSegment(){rule.value?.Segments.push({Name:'新段',Kind:'fixed',Value:'',Sep:'-',Width:0})}
onMounted(async()=>{
  await run(async()=>{await loadTemplates();rule.value=await api.DefaultArchiveRule()})
})
</script>
<template>
<div class="archive">
<p v-if="note" role="status" class="path">{{note}}</p>
<p v-if="result" class="path result">{{result}}</p>
<h3>元数据模板</h3>
<div class="row">
<select v-model="templateId" :disabled="busy" @change="switchTemplate">
<option v-for="t in templates" :key="t.id" :value="t.id">{{t.name}}{{t.builtin?'（内置）':''}}</option>
</select>
<button :disabled="busy" @click="newTemplate(false)">新建</button>
<button :disabled="busy" @click="newTemplate(true)">复制</button>
<button :disabled="busy||!template||template.builtin" @click="deleteTemplate">删除模板</button>
</div>
<template v-if="editing">
<div class="row"><label>模板名<input v-model="editing.name" :disabled="busy"></label>
<label>说明<input v-model="editing.description" :disabled="busy"></label></div>
<div class="grid-scroll"><table class="grid"><thead><tr><th>字段名</th><th>key</th><th>类型</th><th>必填</th><th>默认值</th><th>枚举选项（逗号分隔）</th><th>最大长度</th><th></th></tr></thead>
<tbody><tr v-for="(f,i) in editing.fields" :key="i">
<td><input v-model="f.label" :disabled="busy"></td>
<td><input v-model="f.key" :disabled="busy"></td>
<td><select v-model="f.type" :disabled="busy">
<option value="TEXT">文本</option><option value="DATE">日期</option>
<option value="ENUM">枚举</option><option value="NUMBER">数字</option></select></td>
<td><input type="checkbox" v-model="f.required" :disabled="busy"></td>
<td><input v-model="f.defaultValue" :disabled="busy"></td>
<td><input :value="fieldOptions(f)" :disabled="busy||f.type!=='ENUM'" @change="setFieldOptions(f,($event.target as HTMLInputElement).value)"></td>
<td><input type="number" min="0" v-model.number="f.maxLength" :disabled="busy"></td>
<td><button :disabled="busy" @click="editing.fields.splice(i,1)">删</button></td>
</tr></tbody></table></div>
<div class="row"><button :disabled="busy" @click="addField">加字段</button>
<button class="primary" :disabled="busy" @click="saveTemplate">保存模板</button>
<span class="hint">模板与著录保存在程序数据目录（metadata-templates.json / doc-metadata.json）</span></div>
</template>

<h3>批量著录（当前批次）</h3>
<div v-if="template" class="opts">
<label v-for="f in template.fields" :key="f.key">{{f.label}}
<select v-if="f.type==='ENUM'" v-model="common[f.key]" :disabled="busy">
<option value=""></option><option v-for="o in f.options" :key="o" :value="o">{{o}}</option></select>
<input v-else v-model="common[f.key]" :disabled="busy" :placeholder="f.type==='DATE'?'yyyy-MM-dd':''">
</label>
</div>
<div class="row"><label>档号提取模式<input v-model="pattern" :disabled="busy" size="42"></label>
<label class="check"><input type="checkbox" v-model="overwrite" :disabled="busy">覆盖已有值</label>
<button class="primary" :disabled="busy||!taskReady" @click="apply">套用到当前批次</button>
<span v-if="!taskReady" class="hint">先添加并扫描文件</span></div>

<h3>著录记录与目录</h3>
<div class="row">
<select v-model="recordId" :disabled="busy">
<option value="">共 {{records.length}} 条，选择记录编辑</option>
<option v-for="r in records" :key="r.docId" :value="r.docId">{{r.fileName}} · {{r.values.danghao||r.values.title||''}}</option>
</select>
<button :disabled="busy" @click="validate">校验全部</button>
<button :disabled="busy" @click="exportCatalog('xlsx')">导出 Excel 目录</button>
<button :disabled="busy" @click="exportCatalog('csv')">导出 CSV 目录</button>
<button :disabled="busy" @click="importCatalog">导入目录</button>
</div>
<template v-if="record&&template">
<div class="opts">
<label v-for="f in template.fields" :key="f.key">{{f.label}}{{f.required?' *':''}}
<select v-if="f.type==='ENUM'" v-model="record.values[f.key]" :disabled="busy">
<option value=""></option><option v-for="o in f.options" :key="o" :value="o">{{o}}</option></select>
<input v-else v-model="record.values[f.key]" :disabled="busy">
</label>
</div>
<div class="row"><button class="primary" :disabled="busy" @click="saveRecord">保存著录</button>
<button :disabled="busy" @click="deleteRecord">删除记录</button>
<span class="hint">{{record.docId}}</span></div>
</template>
<div v-if="issues.length" class="issue-box" role="region" aria-label="问题清单">
  <div class="issue-pages"><b>问题清单</b>
    <span aria-live="polite">共 {{issues.length}} 项 · 第 {{issuePage*perIssuePage+1}} 至 {{Math.min((issuePage+1)*perIssuePage,issues.length)}} 项</span>
    <template v-if="issues.length>perIssuePage">
      <button :disabled="busy || issuePage===0" @click="issuePage--">上一页问题</button>
      <button :disabled="busy || (issuePage+1)*perIssuePage>=issues.length" @click="issuePage++">下一页问题</button>
    </template>
  </div>
  <ol :start="issuePage*perIssuePage+1"><li v-for="(issue,i) in pageIssues" :key="issuePage*perIssuePage+i">{{issue}}</li></ol>
</div>

<h3>档号规则与文件夹结构</h3>
<template v-if="rule">
<div class="grid-scroll"><table class="grid"><thead><tr><th>段名</th><th>类型</th><th>值</th><th>前置分隔符</th><th>补零位数</th><th></th></tr></thead>
<tbody><tr v-for="(seg,i) in rule.Segments" :key="i">
<td><input v-model="seg.Name" :disabled="busy"></td>
<td><select v-model="seg.Kind" :disabled="busy"><option value="fixed">固定值</option><option value="seq">流水号</option></select></td>
<td><input v-model="seg.Value" :disabled="busy||seg.Kind==='seq'"></td>
<td><input v-model="seg.Sep" :disabled="busy" size="4"></td>
<td><input type="number" min="0" max="10" v-model.number="seg.Width" :disabled="busy"></td>
<td><button :disabled="busy" @click="rule.Segments.splice(i,1)">删</button></td>
</tr></tbody></table></div>
<div class="row"><button :disabled="busy" @click="addSegment">加段</button>
<label>流水号起始<input type="number" min="0" v-model.number="rule.SeqStart" :disabled="busy"></label>
<label>生成数量<input type="number" min="1" max="10000" v-model.number="ruleCount" :disabled="busy"></label>
<label>文件夹结构<select v-model="rule.Folder" :disabled="busy">
<option value="parts">各段层级+完整档号</option><option value="cumulative">逐层累积</option>
<option value="flat">仅完整档号一层</option><option value="none">不建文件夹</option></select></label>
<label class="check"><input type="checkbox" v-model="rule.SeqInPath" :disabled="busy">流水号单独成层</label>
<button :disabled="busy" @click="previewRule">预览</button>
<button class="primary" :disabled="busy||rule.Folder==='none'" @click="createFolders">创建文件夹</button>
<span class="hint">已存在的文件夹保留不覆盖</span></div>
<ul v-if="preview" class="issues">
<li v-for="(n,i) in preview.Numbers.slice(0,20)" :key="n">{{n}}<span v-if="preview.Paths[i]"> → {{preview.Paths[i]}}</span></li>
<li v-if="preview.Numbers.length>20">…共 {{preview.Numbers.length}} 个</li></ul>
</template>
</div>
</template>
<style scoped>
.archive{margin-top:16px;font-size:13px;text-align:left}
.archive h3{margin:18px 0 8px;font-size:15px}
.row{display:flex;flex-wrap:wrap;gap:10px;align-items:end;margin:8px 0}
.row label,.opts label{display:flex;flex-direction:column;gap:4px;color:var(--muted)}
.row label.check{position:static;flex-direction:row;align-items:center;color:var(--ink);padding-bottom:8px}
.opts{display:flex;flex-wrap:wrap;gap:12px;align-items:end;margin:8px 0}
.archive input,.archive select{min-height:34px;padding:0 8px;border:1px solid var(--border,#ccc);border-radius:8px;background:transparent;color:var(--ink)}
.row>*{max-width:100%;min-width:0}.archive select,.archive input{max-width:100%}
.grid-scroll{overflow-x:auto;min-width:0}.issue-box{margin-top:10px;background:var(--paper);padding:10px 12px;border:1px solid var(--edge);border-radius:8px}
.issue-pages{display:flex;align-items:center;flex-wrap:wrap;gap:6px 10px}
.issue-pages span{color:var(--muted);margin-right:auto}.issue-pages button{min-height:32px;padding:4px 8px;font-size:13px}
.issue-box ol{margin:8px 0 0;padding-left:3rem;line-height:1.55;color:var(--ink);overflow-wrap:anywhere;user-select:text}
.grid{border-collapse:collapse;width:100%;margin:8px 0}
.grid th,.grid td{border:1px solid var(--border,#ccc);padding:4px 6px;text-align:left;font-weight:normal}
.grid input{width:100%;min-height:28px;border:none;padding:0 2px}
.issues{max-height:24vh;overflow:auto;margin:8px 0;padding-left:18px;color:var(--muted)}
.result{padding:10px;background:var(--tint);border-radius:10px;user-select:text;color:var(--ink)}
</style>
