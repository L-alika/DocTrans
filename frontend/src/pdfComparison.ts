// Contract of the bounded, offline Go static-appearance comparison.
export type CompareStatus = 'same'|'different'|'geometry'|'base-only'|'candidate-only'|'limited'|'error'
export interface CompareGeometry { WidthPt:number; HeightPt:number; Rotation:number; VisibleBox:number[] }
export interface CompareRow {
  Position:number; Status:CompareStatus; Base:CompareGeometry|null; Candidate:CompareGeometry|null
  DPI:number; Compared:boolean; ChangedPixels:number; ComparedPixels:number
  GeometryChanged:boolean; Limited:boolean; Note:string
}
export interface CompareReport {
  Version:string; BaseName:string; CandidateName:string; BasePages:number; CandidatePages:number; TotalPositions:number
  Start:number; End:number; NextStart:number; StopReason:string; Warnings:string[]|null; Rows:CompareRow[]
}
export interface ComparePreview {
  Version:string; Row:CompareRow; BasePNG:string; CandidatePNG:string; DifferencePNG:string; PreviewLongEdge:number
}
export const compareLabels:Record<CompareStatus,string> = {
  same:'抽样未见变化',different:'静态外观有差异',geometry:'纸幅 / 页框 / 旋转有差异',
  'base-only':'仅基准有页','candidate-only':'仅待核对有页',limited:'需要人工核对',error:'未能完成比对'
}
export function comparePercent(row:CompareRow):string {
  if(!row.Compared || row.ComparedPixels<=0)return '未比对像素'
  const percent=100*row.ChangedPixels/row.ComparedPixels
  const formatted=percent>0&&percent<.001?'<0.001%':percent.toFixed(3)+'%'
  return formatted+'（'+row.ChangedPixels.toLocaleString('zh-CN')+' 个抽样像素不同）'
}
export function validComparisonReport(r:CompareReport,start:number,expected=''):boolean {
  return !!r&&/^[0-9a-f]{64}$/.test(r.Version)&&(!expected||expected===r.Version)&&Array.isArray(r.Rows)
    &&r.Rows.length>=1&&r.Rows.length<=100&&r.Start===start&&r.End===r.Start+r.Rows.length-1
    &&Number.isInteger(r.TotalPositions)&&r.TotalPositions>=r.End&&r.TotalPositions===Math.max(r.BasePages,r.CandidatePages)
    &&r.NextStart===(r.End<r.TotalPositions?r.End+1:0)
    &&r.Rows.every((x,i)=>x.Position===start+i&&Object.hasOwn(compareLabels,x.Status)
      &&Number.isInteger(x.ChangedPixels)&&Number.isInteger(x.ComparedPixels)&&x.ChangedPixels>=0&&x.ChangedPixels<=x.ComparedPixels
      &&(x.Compared?x.ComparedPixels>0:x.ComparedPixels===0&&x.ChangedPixels===0))
}
export function validComparisonPreview(p:ComparePreview,r:CompareReport,row:CompareRow):boolean {
  if(!p||!p.Row||p.Version!==r.Version||p.Row.Position!==row.Position||p.Row.Status!==row.Status
    ||p.Row.Compared!==row.Compared||p.Row.ChangedPixels!==row.ChangedPixels||p.Row.ComparedPixels!==row.ComparedPixels
    ||p.Row.GeometryChanged!==row.GeometryChanged||p.Row.DPI!==row.DPI)return false
  const imgs=[p.BasePNG,p.CandidatePNG,p.DifferencePNG]
  if(imgs.some(v=>typeof v!=='string')||imgs.reduce((sum,v)=>sum+v.length,0)>10*1024*1024
    ||!Number.isInteger(p.PreviewLongEdge)||p.PreviewLongEdge<0||p.PreviewLongEdge>900)return false
  if(p.Row.Compared&&imgs.some(v=>!v))return false
  if(row.Status==='base-only'&&(p.CandidatePNG||p.DifferencePNG))return false
  if(row.Status==='candidate-only'&&(p.BasePNG||p.DifferencePNG))return false
  return true
}
