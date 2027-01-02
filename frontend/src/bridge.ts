import type {BatchProduct,DeliveryReview,DeliveryReceipt} from './taskDelivery'
import type {ScanCompressionInfo,ScanCompressionResult,ScanCompressionProfile} from './scanCompression'
import type {CompareReport,ComparePreview} from './pdfComparison'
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
export type BatchSpec = {
  Op:string; ConvertOp:string
  Image:ImageOptions; Ocr:OcrOptions; Ofd:OfdOptions; Office:OfficeOptions; Table:TableOptions
}
// Request shape; the persisted BatchTask.Spec still contains all native fields.
export type QueueInputSpec =
  | {Op:'convert';ConvertOp:'images'|'merge'|'split'|'optimize'}
  | {Op:'process';Image:ImageOptions} | {Op:'ocr';Ocr:OcrOptions}
  | {Op:'ofd';Ofd:OfdOptions} | {Op:'office';Office:OfficeOptions} | {Op:'table';Table:TableOptions}
export type BatchItem = {
  Path:string; Name:string; Kind:string; Size:number
  Status:'pending'|'running'|'done'|'failed'; Error:string
  OutputName:string; OutputPath:string; Attempts:number; Pages:number; Bytes:number
  StartedAt:string; FinishedAt:string; Preview:{Name:string;Rows:string[][]}[]|null
}
export type BatchTask = {
  ID:string; Name:string
  Status:'queued'|'running'|'paused'|'done'|'failed'|'cancelled'|'archived'
  Message:string; Source:string; OutputDir:string; Spec:BatchSpec
  Items:BatchItem[]; Products?:BatchProduct[]; WholeOutcome?:"produced"|"no-gain"|"failed"; CreatedAt:string; UpdatedAt:string
  Done:number; Failed:number; Pending:number; Running:number
  // Current process ownership, independent of item Running count. Optional
  // only for older local component responses.
  WorkerActive?:boolean
  // Queue exit gate, even if this task no longer owns a worker.
  ActionsFrozen?:boolean
}
export type WatchRule = {
  ID:string; Name:string; SourceDir:string; OutputDir:string; Spec:BatchSpec
  Extensions:string[]|null; IncludeSubdirs:boolean; Enabled:boolean
  ScanIntervalSec:number; StableScans:number; MaxAttempts:number
  Disposition:'keep'|'archive-copy'; DispositionNotice?:string; ProcessedDir:string
  CreatedAt:string; UpdatedAt:string; LastScanAt:string; LastError:string
}
export type WatchRuleView = {Rule:WatchRule; Submitted:number; Done:number; Failed:number; ArchiveIssues:number}
export type WatchHistory = {RuleID:string; RuleName:string; Path:string; Status:string; Message:string; At:string}
export type FulltextStats = {Docs:number; Pages:number; Chars:number; UnverifiedDocs?:number}
export type IndexResult = {Indexed:number; Skipped:number; Failed:number; Removed:number; Message:string; Errors:string[]|null}
export type SearchHit = {Path:string; Name:string; Page:number; PageUnverified?:boolean; Snippet:string; MatchStart:number; MatchLength:number; Count:number}
export type SearchResult = {Hits:SearchHit[]; Total:number; Message:string}
export type LicenseStatus = {
  State:string; MachineCode:string; MacAddress:string; Version:string
  ExpiresAt:string; DaysLeft:number; TrialDaysLeft:number
  Features:string[]|null; Restricted:boolean; Message:string
}
export type UpdateConfig = {ManifestURL:string}
export type UpdateInfo = {
  CurrentVersion:string; LatestVersion:string; HasUpdate:boolean
  URL:string; SHA256:string; Notes:string; PublishedAt:string; Message:string
}
export type LegacyCandidate = {Path:string; Found:string[]}
export type MigrationEntry = {Source:string; Dest:string; Action:string; Bytes:number; Note:string}
export type MigrationReport = {
  SourceRoot:string; DryRun:boolean; Entries:MigrationEntry[]|null
  Copied:number; Skipped:number; Errors:number; Message:string
}
export type PresetOptions =
  | {tool:'process'; image:ImageOptions} | {tool:'ocr'; ocr:OcrOptions}
  | {tool:'ofd'; ofd:OfdOptions} | {tool:'office'; office:OfficeOptions}
  | {tool:'table'; table:TableOptions} | {tool:'qc'; qc:QcOptions}
export type ConversionPreset = PresetOptions & {name:string}
export type PresetShelf = {items:ConversionPreset[]; state:'ready'|'backup'|'damaged'; revision:string}
export type PresetAction = 'create'|'replace'|'remove'|'recover'
export type PageNumberInfo = {Version:string; Pages:number; Margin:number}
export type PageNumberOptions = {First:number;Last:number;Start:number;FontSize:number;Position:'left'|'center'|'right'}
export type PageNumberResult = ConvertResult & {Numbered:number;FileName:string}
export type DuplexReview = {Token:string;Sources:[{Path:string;Pages:number},{Path:string;Pages:number}]}
export type DuplexRequest = {Front:1|2;BackOrder:"same"|"reverse";ConfirmTail:boolean;Confirmed:boolean}
export type TextReviewPage = {Version:string;Format:'PDF'|'OFD';Page:number;Pages:number;Status:'text'|'blank'|'no-text'|'unreadable';Message:string;Text:string;SignaturePresent:boolean}
export type TextReviewResult = {Dir:string;FileName:string;Pages:number;TextPages:number;BlankPages:number;NoTextPages:number;Cancelled:boolean}
export type RuntimeComponent={ID:string;Title:string;State:'files'|'verified'|'missing'|'failed'|'unverified';Source:string;Message:string;Details:string[]}
export type RuntimeDiagnosis={Components:RuntimeComponent[]|null;Probed:boolean;Cancelled:boolean;Notice:string}
interface Bridge {
  InspectScanCompression(id:number,token:string):Promise<ScanCompressionInfo>
  CompressScanPDF(id:number,version:string,quality:ScanCompressionProfile,token:string):Promise<ScanCompressionResult>
  CancelScanCompression(token:string):Promise<boolean>
  ReviewTextPage(id:number,page:number,version:string):Promise<TextReviewPage>
  CopyTextReview(id:number,page:number,version:string):Promise<void>
  ExportTextReview(id:number,page:number,version:string,token:string):Promise<TextReviewResult>
  CancelTextReviewExport(token:string):Promise<boolean>
  RuntimeDiagnostics(probe:boolean,token:string):Promise<RuntimeDiagnosis>
  CancelRuntimeDiagnostics(token:string):Promise<boolean>
  InspectDuplex(id:number):Promise<DuplexReview>
  CloseDuplex(token:string):Promise<void>
  ExportDuplex(id:number,token:string,request:DuplexRequest):Promise<ConvertResult>
  RunPDFComparison(id:number,start:number,expected:string,token:string):Promise<CompareReport>
  PreviewPDFComparison(id:number,position:number,version:string,token:string):Promise<ComparePreview>
  CancelPDFComparison(token:string):Promise<boolean>
  ConversionPresets():Promise<PresetShelf>
  ChangeConversionPreset(action:PresetAction,revision:string,preset:ConversionPreset|{name:string}):Promise<PresetShelf>
  PageNumberInfo(id:number):Promise<PageNumberInfo>
  NumberPages(id:number,version:string,options:PageNumberOptions):Promise<PageNumberResult>
  LicenseStatus():Promise<LicenseStatus>
  ActivateLicense(code:string):Promise<LicenseStatus>
  ImportLicenseFile():Promise<LicenseStatus>
  DeactivateLicense():Promise<LicenseStatus>
  AppVersion():Promise<string>
  UpdateConfig():Promise<UpdateConfig>
  SaveUpdateConfig(cfg:UpdateConfig):Promise<void>
  CheckUpdate():Promise<UpdateInfo>
  DownloadUpdate():Promise<string>
  LegacyCandidates():Promise<LegacyCandidate[]>
  MigrateLegacy(sourceRoot:string,dryRun:boolean):Promise<MigrationReport>
  BeginImages(id:number,version:string,format:string,dpi:number,count:number):Promise<boolean>
  SaveImage(seq:number,encoded:string):Promise<void>
  EndImages(commit:boolean):Promise<string>
  ExportPages(id:number,version:string,edits:{Page:number;Turn:number}[]):Promise<{Dir:string;Bytes:number;Pages:number}>
  CancelProcess():Promise<void>
  CreateBatchTask(id:number,spec:QueueInputSpec):Promise<BatchTask>
  ReviewBatchDelivery(id:string,token:string):Promise<DeliveryReview>
  ExportBatchDelivery(id:string,version:string,includePaths:boolean,token:string):Promise<DeliveryReceipt>
  CancelBatchDelivery(token:string):Promise<boolean>
  TaskQueueAccepting?():Promise<boolean>
  BatchTasks():Promise<BatchTask[]>
  ControlBatchTask(id:string,action:string):Promise<void>
  RetryBatchItem(id:string,index:number):Promise<void>
  WatchRules():Promise<WatchRuleView[]>
  SaveWatchRule(rule:WatchRule):Promise<WatchRule>
  DeleteWatchRule(id:string):Promise<void>
  SetWatchEnabled(id:string,enabled:boolean):Promise<void>
  ScanWatchNow(id:string):Promise<number>
  RetryWatchFailed(id:string):Promise<number>
  WatchHistory(ruleId:string):Promise<WatchHistory[]>
  PickDirectory(title:string):Promise<string>
  FulltextStats():Promise<FulltextStats>
  SearchFulltext(query:string):Promise<SearchResult>
  IndexBatch(id:number):Promise<IndexResult>
  IndexFolder():Promise<IndexResult>
  PruneFulltext():Promise<number>
  ClearFulltext():Promise<void>
  OcrStatus():Promise<OcrStatus>
  OfficeStatus():Promise<OfficeStatus>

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
