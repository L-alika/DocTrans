export const presets = ['quick','hd','archive'] as const
export type Settings = { Dark:boolean; Mode:typeof presets[number] }
export type Task = {
  ID:number; Name:string; Status:'queued'|'running'|'paused'|'done'|'cancelled'
  LastError:string; Count:number; Bytes:number; Errors:number; Skipped:number; Hits:number
  ByKind:Record<string,number>
}
export type Row = {Path:string;Kind:string;Size:number;Detail:string}
export type ImageOptions = {
  Format:'keep'|'jpeg'|'png'|'tiff'; Quality:number; Scale:number
  MaxWidth:number; MaxHeight:number; DPI:number
  Gray:boolean; Trim:boolean; Enhance:boolean
}
export type OcrOptions = {DPI:number; Deskew:boolean}
export type OcrStatus = {Ready:boolean; ModelVersion:string; Message:string}
export type OfdOptions = {Mode:'single'|'double'; DPI:number; Deskew:boolean}
export type OfficeOptions = {Output:'pdf'|'ofd-single'|'ofd-double'; Deskew:boolean}
export type OfficeStatus = {Ready:boolean; Version:string; Message:string}
export type ConvertResult = {Dir:string;Message:string;Pages:number;Bytes:number;Done:number;Failed:number}
interface Bridge {
  BeginImages(id:number,version:string,format:string,dpi:number,count:number):Promise<boolean>
  SaveImage(seq:number,encoded:string):Promise<void>
  EndImages(commit:boolean):Promise<string>
  ExportPages(id:number,version:string,edits:{Page:number;Turn:number}[]):Promise<{Dir:string;Bytes:number;Pages:number}>
  Convert(id:number,op:string):Promise<ConvertResult>
  ProcessImages(id:number,options:ImageOptions):Promise<ConvertResult>
  CancelProcess():Promise<void>
  OcrStatus():Promise<OcrStatus>
  RunOcr(id:number,options:OcrOptions):Promise<ConvertResult>
  RunOfd(id:number,options:OfdOptions):Promise<ConvertResult>
  OfficeStatus():Promise<OfficeStatus>
  RunOffice(id:number,options:OfficeOptions):Promise<ConvertResult>
  Move(id:number,index:number,delta:number):Promise<void>
  Pick(folder:boolean):Promise<number>
  Tasks():Promise<Task[]>
  Control(id:number,action:string):Promise<void>
  Page(id:number,offset:number):Promise<Row[]>
  ClearCache():Promise<void>
  Settings():Promise<Settings>
  Save(settings:Settings):Promise<void>
}
declare global {
  interface Window {
    go?: { main: {App:Bridge} }
    runtime?: {
      EventsOn(name:string, callback:(value:any)=>void):()=>void
      OnFileDrop(cb:()=>void,useTarget:boolean):void
      OnFileDropOff():void
    }
  }
}
export const desktop=window.go?.main?.App
