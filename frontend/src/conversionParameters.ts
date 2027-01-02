import type {ImageOptions,QcOptions,PresetOptions,QueueInputSpec} from './bridge'
import type {Tool} from './conversionDesk'

type NumericDraft = number|''
type ImageField = 'Quality'|'Scale'|'MaxWidth'|'MaxHeight'
export type ImageDraft = Omit<ImageOptions,ImageField> & Record<ImageField,NumericDraft>
export type QcDraft = Record<keyof QcOptions,NumericDraft>
export type ParameterField = ImageField|keyof QcOptions
type Issue = {fields:ParameterField[];message:string}
type Checked<T> = {value:T;issue:null}|{value:null;issue:Issue}
const bad = (message:string,...fields:ParameterField[]) => ({value:null,issue:{fields,message}})
const number = (v:NumericDraft) => typeof v==='number'?v:NaN
const integer = (v:number,min:number,max:number) => Number.isInteger(v)&&v>=min&&v<=max
const between = (v:number,min:number,max:number) => Number.isFinite(v)&&v>=min&&v<=max

export function checkImage(d:ImageDraft):Checked<ImageOptions>{
  const Quality=number(d.Quality),Scale=number(d.Scale)
  // The two optional size controls say "不限"; zero is the native sentinel.
  // A partially typed, invalid number is NaN, not an empty optional control.
  const MaxWidth=d.MaxWidth===''?0:d.MaxWidth,MaxHeight=d.MaxHeight===''?0:d.MaxHeight
  if(!integer(Quality,1,100))return bad('JPG 质量请输入 1 至 100 的整数。','Quality')
  if(!integer(Scale,10,100))return bad('缩放比例请输入 10 至 100 的整数。','Scale')
  if(!integer(MaxWidth,0,16384))return bad('最大宽度请输入 0 至 16384 的整数，或留空表示不限。','MaxWidth')
  if(!integer(MaxHeight,0,16384))return bad('最大高度请输入 0 至 16384 的整数，或留空表示不限。','MaxHeight')
  return {value:{Format:d.Format,Quality,Scale,MaxWidth,MaxHeight,DPI:d.DPI,Gray:d.Gray,Trim:d.Trim,Enhance:d.Enhance},issue:null}
}

// Match QcOptions.withDefaults/valid in the desktop core. Compare the effective
// thresholds, but retain an explicitly chosen zero in the saved/wire payload.
export const qcDefaults:QcOptions={DpiWarn:200,DpiFail:150,BlankPercent:0.1,NearBlankPercent:1,BlurWarn:500,BlurFail:100,MaxPages:100}
export function checkQc(d:QcDraft):Checked<QcOptions>{
  const DpiWarn=number(d.DpiWarn),DpiFail=number(d.DpiFail),BlankPercent=number(d.BlankPercent),NearBlankPercent=number(d.NearBlankPercent)
  const BlurWarn=number(d.BlurWarn),BlurFail=number(d.BlurFail),MaxPages=number(d.MaxPages)
  if(!integer(DpiWarn,0,2400))return bad('DPI 警告线请输入 0 至 2400 的整数。','DpiWarn')
  if(!integer(DpiFail,0,2400))return bad('DPI 不合格线请输入 0 至 2400 的整数。','DpiFail')
  if((DpiFail||qcDefaults.DpiFail)>(DpiWarn||qcDefaults.DpiWarn))return bad('DPI 不合格线不能高于警告线（填 0 时按默认值比较）。','DpiFail','DpiWarn')
  if(!between(BlankPercent,0,100))return bad('空白页比例请输入 0 至 100 的数值。','BlankPercent')
  if(!between(NearBlankPercent,0,100))return bad('近空白比例请输入 0 至 100 的数值。','NearBlankPercent')
  if((BlankPercent||qcDefaults.BlankPercent)>(NearBlankPercent||qcDefaults.NearBlankPercent))return bad('空白页比例不能高于近空白比例（填 0 时按默认值比较）。','BlankPercent','NearBlankPercent')
  if(!Number.isFinite(BlurWarn)||BlurWarn<0)return bad('模糊警告线请输入不小于 0 的数值。','BlurWarn')
  if(!Number.isFinite(BlurFail)||BlurFail<0)return bad('模糊不合格线请输入不小于 0 的数值。','BlurFail')
  if((BlurFail||qcDefaults.BlurFail)>(BlurWarn||qcDefaults.BlurWarn))return bad('模糊不合格线不能高于警告线（填 0 时按默认值比较）。','BlurFail','BlurWarn')
  if(!integer(MaxPages,0,10000))return bad('每份逐页上限请输入 0 至 10000 的整数。','MaxPages')
  return {value:{DpiWarn,DpiFail,BlankPercent,NearBlankPercent,BlurWarn,BlurFail,MaxPages},issue:null}
}

// Go receives a fresh BatchSpec (omitted fields take zero values). Do not
// serialize hidden tools' drafts, nor any task, file or output location.
export function queueInput(id:Tool,p:PresetOptions|null):QueueInputSpec|null{
  switch(id){
    case 'images':case 'merge':case 'split':case 'optimize': return {Op:'convert',ConvertOp:id}
  }
  if(!p||p.tool!==id)return null
  switch(p.tool){
    case 'process':return {Op:'process',Image:p.image}
    case 'ocr':return {Op:'ocr',Ocr:p.ocr}
    case 'ofd':return {Op:'ofd',Ofd:p.ofd}
    case 'office':return {Op:'office',Office:p.office}
    case 'table':return {Op:'table',Table:p.table}
    default:return null // QC and manual editors do not use the queue endpoint.
  }
}
