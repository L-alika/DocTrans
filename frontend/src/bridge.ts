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

export type QcOptions = {DpiWarn:number;DpiFail:number;BlankPercent:number;NearBlankPercent:number;BlurWarn:number;BlurFail:number;MaxPages:number}
export type QcCheck = {Name:string;Status:string;Measured:string;Message:string}
export type QcFileResult = {Path:string;Name:string;Status:string;Size:number;Pages:number;Checks:QcCheck[]}
export type QcReport = {Dir:string;Message:string;Total:number;Pass:number;Warn:number;Fail:number;Files:QcFileResult[]}
export type MetaField = {key:string;label:string;type:string;required:boolean;defaultValue?:string;options?:string[];maxLength?:number}
export type MetaTemplate = {id:string;name:string;description?:string;builtin:boolean;fields:MetaField[]}
export type MetaRecord = {docId:string;fileName:string;templateId:string;values:Record<string,string>;updatedAt:string}
export type MetaIssue = {DocID:string;FileName:string;FieldKey:string;Label:string;Message:string}
export type ApplyResult = {Applied:number;Skipped:string[];Issues:MetaIssue[];Message:string}
export type ImportResult = {Matched:number;Created:number;Issues:string[];Message:string}
export type ArchiveSegment = {Name:string;Kind:string;Value:string;Sep:string;Width:number}
export type ArchiveRule = {Segments:ArchiveSegment[];SeqStart:number;Folder:string;SeqInPath:boolean}
export type ArchivePreview = {Numbers:string[];Paths:string[]}
export type TableOptions = {Format:'xlsx'|'csv';Deskew:boolean}
export type TableResult = {Dir:string;Message:string;Pages:number;Bytes:number;Done:number;Failed:number;Preview:{Name:string;Rows:string[][]}[]}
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

  RunQc(id:number,options:QcOptions):Promise<QcReport>
  ArchiveTemplates():Promise<MetaTemplate[]>
  SaveArchiveTemplate(template:MetaTemplate):Promise<MetaTemplate>
  DeleteArchiveTemplate(id:string):Promise<void>
  ArchiveRecords(templateId:string):Promise<MetaRecord[]>
  SaveArchiveRecord(docId:string,fileName:string,templateId:string,values:Record<string,string>):Promise<MetaRecord>
  DeleteArchiveRecord(docId:string):Promise<void>
  ValidateArchive(templateId:string):Promise<MetaIssue[]>
  ApplyMetadata(id:number,templateId:string,common:Record<string,string>,pattern:string,overwrite:boolean):Promise<ApplyResult>
  ExportCatalog(templateId:string,format:string):Promise<ConvertResult>
  ImportCatalog(id:number,templateId:string):Promise<ImportResult>
  DefaultArchiveRule():Promise<ArchiveRule>
  PreviewArchiveNumbers(rule:ArchiveRule,count:number):Promise<ArchivePreview>
  CreateArchiveFolders(rule:ArchiveRule,count:number):Promise<ConvertResult>
  RunTable(id:number,options:TableOptions):Promise<TableResult>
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
