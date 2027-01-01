export type DuplexOrder = 'same'|'reverse'
export type DuplexItem = {side:1|2; page:number; face:'正面'|'反面'}
export function planDuplex(counts: [number,number], front:1|2|0, backOrder:DuplexOrder|''){
 if(!front)return {items:[] as DuplexItem[],tail:false,problem:'请选择正面文件。'}
 const back:1|2=front===1?2:1, n=counts[front-1],m=counts[back-1]
 if(n+m>1000)return {items:[] as DuplexItem[],tail:false,problem:'两份 PDF 合计暂支持 1000 页以内。'}
 if(!Number.isSafeInteger(n)||!Number.isSafeInteger(m)||m<1||(n!==m&&n!==m+1))
  return {items:[] as DuplexItem[],tail:false,problem:'页数不匹配：正反面必须相等，或正面恰好多 1 页。请核对是否漏扫。'}
 if(!backOrder)return {items:[] as DuplexItem[],tail:n>m,problem:'请明确选择反面的扫描顺序。'}
 const items:DuplexItem[]=[]
 for(let i=1;i<=n;i++){
  items.push({side:front,page:i,face:'正面'})
  if(i<=m)items.push({side:back,page:backOrder==='reverse'?m+1-i:i,face:'反面'})
 }
 return {items,tail:n>m,problem:''}
}
