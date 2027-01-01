import type {Row, Task} from './bridge'
import {imageProblem, tools} from './conversionDesk'
import type {Tool} from './conversionDesk'

type Entry = (typeof tools)[number]
type Batch = Pick<Task,'Status'|'Count'|'ByKind'>
export type Match = {state:'match'|'mismatch'|'unchecked';label:string;detail:string}

// Only describe existing operations: PDF compression defaults to structure
// optimization, with separately confirmed lossy compression for eligible
// pure scans. Neither QC nor the page editor promises automatic blank-page deletion.
const aliases:Partial<Record<Tool,string[]>> = {
  images:['照片合成','图片转PDF','JPG转PDF','PNG转PDF','多张图片做一份文档'],
  pages:['旋转页面','调整页序','交换页面','页面排序','提取指定页','手工删除页面','裁掉不要的页'],
  raster:['PDF转JPG','PDF转PNG','PDF转图片','页面导出为图片','逐页保存照片'],
  merge:['合并文档','拼接PDF','多个PDF合为一份','合订PDF','双面扫描','正反面扫描合并','交错合并','奇偶页交错','duplex','merge'],
  compare:['视觉对比','视觉比对','PDF对照','版本对比','找出页面变化','compare'],
  split:['分开PDF','PDF拆页','逐页分割','每页单独保存','split'],
  optimize:['减小文件体积','PDF体积优化','文件太大','扫描PDF有损压缩','扫描图片压缩','压缩扫描件','compress'],
  'page-numbers':['页脚编号','加页码','连续编号','文档编号','page number'],
  office:['Word转PDF','Excel转PDF','PPT转PDF','DOCX转PDF','XLSX转PDF','办公文档','电子表格输出'],
  process:['改图片尺寸','图片缩小','转灰度','照片去白边','图片格式转换','设置DPI','图片压缩','扫描增强'],
  'text-review':['提取文字层','已有文字','按页文字','复制PDF文字','PDF转TXT','OFD文字导出','文字核对','查看OCR结果'],
  ocr:['OCR','识别文字','提取扫描文字','双层PDF','可复制文字','把扫描件变成可搜索文档','文字识别'],
  table:['表格转Excel','识别表格内容','图片转Excel','表格转CSV','扫描表格'],
  qc:['质量检查','空白页检查','清晰度检查','模糊度检查','扫描质量','检查DPI'],
  ofd:['PDF转OFD','图像转OFD','单层OFD','双层OFD','版式文件']
}
export function normalizeToolTerm(s:string){
  return s.normalize('NFKC').toLowerCase().replace(/[\p{P}\p{Z}\s]+/gu,'')
}
function searchTerms(q:string){
  // "OCR 识别" and "OCR识别" both match; Chinese phrases remain whole
  // rather than matching dozens of unrelated entries character by character.
  return q.normalize('NFKC').toLowerCase().match(/\p{Script=Han}+|(?:(?!\p{Script=Han})[\p{L}\p{N}])+/gu)?.map(normalizeToolTerm).filter(Boolean)||[]
}
export function findTools(query:string,entries:readonly Entry[]=tools):Entry[]{
  const q=normalizeToolTerm(query)
  if(!q)return [...entries]
  const terms=searchTerms(query)
  return entries.map((entry,index)=>{
    const title=normalizeToolTerm(entry.title)
    const intent=(aliases[entry.id]||[]).map(normalizeToolTerm)
    const meta=[entry.action,entry.detail,entry.group,entry.id].map(normalizeToolTerm)
    const all=[title,...intent,...meta]
    let score=0
    if(title===q)score=100
    else if(title.includes(q))score=80
    else if(intent.some(v=>v===q))score=75
    else if(intent.some(v=>v.includes(q)))score=60
    else if(meta.some(v=>v.includes(q)))score=40
    else if(terms.length>0&&terms.every(t=>all.some(v=>v.includes(t))))score=20
    return {entry,score,index}
  }).filter(v=>v.score>0).sort((a,b)=>b.score-a.score||a.index-b.index).map(v=>v.entry)
}
function match(detail:string):Match{return {state:'match',label:'文件类型匹配',detail}}
function mismatch(detail:string):Match{return {state:'mismatch',label:'当前批次不匹配',detail}}
function unchecked(detail:string):Match{return {state:'unchecked',label:'待检查',detail}}
export function currentToolMatch(tool:Tool,batch:Batch|undefined,rows:readonly Pick<Row,'Path'>[]):Match {
  if(!batch)return unchecked('尚未选择文件。可以先选择工具。')
  if(batch.Status!=='done')return unchecked('请先完成文件扫描，再确认能否处理。')
  if(batch.Count<=0)return unchecked('本批次没有可处理文件。')
  const count=batch.Count,k=batch.ByKind??{},images=k['图片']||0,pdfs=k.PDF||0
  if(tool==='images'){
    if(images!==count)return mismatch('图片合成 PDF 需要单独选择 JPG、PNG 图片。')
    const invalid=imageProblem([...rows])
    if(invalid)return mismatch('已读取的文件中包含非 JPG/PNG 图片。可选择其他图片工具。')
    return match(rows.length===count?'本批显示为 JPG/PNG 图片；执行前仍检查文件。':'当前文件为图片；尚需检查完整批次的扩展名。')
  }
  if(tool==='process')return images===count?match('本批为图片；执行前检查支持格式。'):mismatch('请选择图片批次。')
  if(tool==='office')return k.Office===count?match('本批为 Office 文档；还需检查 Office 组件。'):mismatch('请选择 Office 文档批次。')
  if(['ocr','ofd','qc','table'].includes(tool))return images+pdfs===count?match('本批为图片或 PDF；执行前核对文件内容或所需组件。'):mismatch('请单独选择图片或 PDF。')
  if(tool==='compare')return pdfs===count&&count===2?match('本批恰好有两份 PDF；比较静态渲染，不证明文件或文字层完全一致。'):mismatch('视觉对比需要恰好两份 PDF。')
  if(tool==='text-review')return count===1&&(pdfs===1||k.OFD===1)?match('本批为一份 PDF 或 OFD；需要核实文字层是否可读取。'):mismatch('请单独选择一份 PDF 或 OFD。')
  if(tool==='merge')return pdfs===count&&count>=2?match('本批有至少两份 PDF。'):mismatch('合并需要至少两份 PDF。')
  if(tool==='optimize')return pdfs===count&&count===1?match('本批是一份 PDF；默认优化结构，扫描有损另需普通扫描页预检。'):mismatch('压缩需要单独选择一份 PDF。')
  if(['pages','raster','split','page-numbers'].includes(tool)){
    return pdfs===count&&count===1?match('本批是一份 PDF。'):mismatch('此工具每次需要单独选择一份 PDF。')
  }
  // Do not guess the eligibility of new tools. Their own established guards
  // remain the authority. Search still automatically includes their metadata.
  return unchecked('选择工具后，按其实际处理要求检查。')
}
