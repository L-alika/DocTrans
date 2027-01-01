export type ScanCompressionProfile = 'clear'|'balanced'|'compact'
export const scanProfiles: {id:ScanCompressionProfile;name:string;dpi:number;quality:number;detail:string}[]=[
 {id:'clear',name:'清晰优先',dpi:300,quality:92,detail:'保留更多扫描细节，体积收益可能较少。'},
 {id:'balanced',name:'均衡',dpi:200,quality:85,detail:'适合普通文档的日常传阅副本。'},
 {id:'compact',name:'节省空间',dpi:150,quality:76,detail:'进一步减少像素与编码质量，小字、印章及细线可能受损。'}
]
export interface ScanCompressionInfo { Version:string;SourceBytes:number;Pages:number;Images:number;MinDPI:number;MaxDPI:number }
export interface ScanCompressionResult {
 Saved:boolean;Cancelled:boolean;MeasuredCandidate:boolean;SourceBytes:number;OutputBytes:number
 Pages:number;ChangedImages:number;ChangedPages:number;BeforeMinDPI:number;BeforeMaxDPI:number
 AfterMinDPI:number;AfterMaxDPI:number;Dir:string;FileName:string;Message:string
}
export function validScanInfo(v:ScanCompressionInfo):boolean{
 return !!v&&/^[a-f0-9]{64}$/.test(v.Version)&&Number.isSafeInteger(v.SourceBytes)&&v.SourceBytes>0&&v.SourceBytes<=128*1024*1024
  &&Number.isInteger(v.Pages)&&v.Pages>=1&&v.Pages<=200&&Number.isInteger(v.Images)&&v.Images>=1&&v.Images<=v.Pages
  &&Number.isFinite(v.MinDPI)&&Number.isFinite(v.MaxDPI)&&v.MinDPI>0&&v.MaxDPI>=v.MinDPI
}
export function validScanResult(v:ScanCompressionResult,info:ScanCompressionInfo):boolean{
 if(!v||typeof v.Saved!=='boolean'||typeof v.Cancelled!=='boolean')return false
 if(v.Cancelled)return !v.Saved&&!v.Dir&&!v.FileName
 if(v.SourceBytes!==info.SourceBytes||v.Pages!==info.Pages||!Number.isSafeInteger(v.OutputBytes)||v.OutputBytes<0||!v.Message)return false
 if(!Number.isInteger(v.ChangedImages)||!Number.isInteger(v.ChangedPages)||v.ChangedImages<0||v.ChangedImages>info.Images||v.ChangedPages<0||v.ChangedPages>info.Pages)return false
 if(!v.Saved)return !v.Dir&&!v.FileName&&(v.MeasuredCandidate?v.OutputBytes>=v.SourceBytes:v.OutputBytes===0)
 return v.MeasuredCandidate&&v.OutputBytes>0&&v.OutputBytes<v.SourceBytes&&v.ChangedImages>0&&v.ChangedPages>0&&!!v.Dir&&v.FileName==='scan-compressed.pdf'
  &&Number.isFinite(v.AfterMinDPI)&&Number.isFinite(v.AfterMaxDPI)&&v.AfterMinDPI>0&&v.AfterMaxDPI>=v.AfterMinDPI&&v.AfterMaxDPI<=info.MaxDPI+.01
}
export function scanBytes(n:number){
 return n<1024? n+' B':n<1024*1024?(n/1024).toFixed(1)+' KiB':(n/1024/1024).toFixed(2)+' MiB'
}
export function scanSavedPercent(v:ScanCompressionResult){
 return v.Saved&&v.SourceBytes>0?((v.SourceBytes-v.OutputBytes)*100/v.SourceBytes).toFixed(1)+'%':'未保留副本'
}
export function dpiRange(min:number,max:number){
 return Math.abs(min-max)<.05?min.toFixed(1)+' DPI':min.toFixed(1)+'–'+max.toFixed(1)+' DPI'
}
