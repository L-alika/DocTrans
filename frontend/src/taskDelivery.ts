export type BatchProduct={Name:string;Path:string;SHA256:string;Pages:number;Bytes:number}
export type DeliveryIssue={Name:string;State:string}
export type DeliveryReview={
 Version:string;CheckedAt:string;Inputs:number;Succeeded:number;Failed:number;Pending:number;Running:number;Skipped:number
 Products:number;Matching:number;Missing:number;Changed:number;Unverified:number;Unknown:number;Unresolved:number;SourceIssues:number;Issues:DeliveryIssue[]
}
export type DeliveryReceipt={Cancelled:boolean;Path:string;Rows:number;Review:DeliveryReview}
export function validDeliveryReview(v:DeliveryReview):boolean{
 if(!v||!(/^[0-9a-f]{64}$/).test(v.Version)||typeof v.CheckedAt!=='string'||!v.CheckedAt||!Array.isArray(v.Issues)||v.Issues.length>12)return false
 if(!v.Issues.every(i=>typeof i?.Name==='string'&&typeof i?.State==='string'))return false
 const counts=[v.Inputs,v.Succeeded,v.Failed,v.Pending,v.Running,v.Skipped,v.Products,v.Matching,v.Missing,v.Changed,v.Unverified,v.Unknown,v.Unresolved,v.SourceIssues]
 return counts.every(n=>Number.isSafeInteger(n)&&n>=0&&n<=20000)&&v.Inputs>0&&v.SourceIssues<=v.Inputs
  &&v.Succeeded+v.Failed+v.Pending+v.Running+v.Skipped===v.Inputs
  &&v.Matching+v.Missing+v.Changed+v.Unverified+v.Unknown===v.Products
  &&v.Inputs+v.Products+v.Unresolved<=20000
}
export function validDeliveryReceipt(v:DeliveryReceipt,review:DeliveryReview):boolean{
 if(!v||typeof v.Cancelled!=='boolean'||typeof v.Path!=='string')return false
 if(v.Cancelled)return !v.Path&&v.Rows===0
 return !!v.Path&&v.Path.toLowerCase().endsWith('.csv')&&validDeliveryReview(v.Review)&&v.Review.Version===review.Version
   &&v.Rows===review.Inputs+review.Products+review.Unresolved
}
export function deliveryBytes(n:number){return n<1024?n+' B':n<1048576?(n/1024).toFixed(1)+' KiB':(n/1048576).toFixed(2)+' MiB'}
