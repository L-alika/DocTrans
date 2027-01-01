import type { Row, Settings, Task } from './bridge'

export type Mode = Settings['Mode']
export type Tool = 'images' | 'pages' | 'raster' | 'merge' | 'split' | 'optimize' | 'page-numbers' | 'compare' | 'text-review' | 'process' | 'ocr' | 'ofd' | 'office' | 'qc' | 'table'
export const modes: { id: Mode; title: string; detail: string }[] = [
  { id: 'quick', title: '快速转换', detail: '按文件类型直接处理，不做文字识别。' },
  { id: 'hd', title: '高清转换', detail: '识别扫描件，生成可搜索的 PDF；Office 文档保留原有文字。' },
  { id: 'archive', title: '档案专业', detail: '先检查扫描件质量，再按需输出 OFD 或进入档案著录。' }
]
export const tools: { id: Tool; title: string; group: string; action: string; detail: string }[] = [
  { id: 'images', title: '图片合成 PDF', group: 'PDF', action: '合成 PDF', detail: 'JPG、PNG 按当前文件顺序合成一份 PDF。' },
  { id: 'pages', title: '管理 PDF 页面', group: 'PDF', action: '打开页面编辑器', detail: '在编辑器内排序、旋转、提取和删除页面，再另存为新文件。' },
  { id: 'raster', title: 'PDF 逐页转图片', group: 'PDF', action: '选择导出页面', detail: '在页面编辑器选择页面并导出 PNG 或 JPG。' },
  { id: 'merge', title: '合并 PDF', group: 'PDF', action: '合并 PDF', detail: '按清单接续合并；两份扫描 PDF 可选择正反面逐页交错合并。' },
  { id: 'split', title: '拆分 PDF', group: 'PDF', action: '拆分 PDF', detail: '将一份 PDF 逐页保存为独立文件。' },
  { id: 'optimize', title: '压缩 PDF', group: 'PDF', action: '压缩 PDF', detail: '默认优化 PDF 结构，不重压原图。普通纯扫描 PDF 可另选扫描图像有损压缩。' },
  { id: 'page-numbers', title: '添加 PDF 页码', group: 'PDF', action: '设置页码', detail: '为单份 PDF 的指定页面添加连续页脚编号，另存为新文件。' },
  { id: 'compare', title: 'PDF 视觉对比', group: 'PDF', action: '开始视觉对比', detail: '清单第 1 份为基准，第 2 份为待核对（可调整顺序）；按页序位置比对静态可见抽样，不改动原件。' },
  { id: 'office', title: 'Office 导出', group: '文档', action: '导出文档', detail: '用本地 Office 转换组件导出 PDF 或 OFD。' },
  { id: 'process', title: '图片处理', group: '图像与识别', action: '处理图片', detail: '调整图片格式、大小或清晰度，保留原文件。' },
  { id: 'ocr', title: '扫描件转可搜索 PDF', group: '图像与识别', action: '识别为 PDF', detail: '本地识别扫描图片或扫描 PDF 的文字，不用于重做已有文字层的 PDF。' },
  { id: 'text-review', title: '查看文字层', group: '图像与识别', action: '查看已有文字', detail: '按物理页查看、复制并另存 UTF-8 TXT；支持普通 PDF 和 OFD，不重新 OCR。' },
  { id: 'table', title: '表格识别', group: '图像与识别', action: '识别表格', detail: '从扫描图片或 PDF 识别表格，导出 Excel 或 CSV。' },
  { id: 'qc', title: '转换前质检', group: '归档', action: '生成质检报告', detail: '检查 DPI、空白页与模糊度，输出 CSV，不改动原件。' },
  { id: 'ofd', title: 'OFD 输出', group: '归档', action: '导出 OFD', detail: '从图片或 PDF 生成新 OFD；单层不做 OCR，双层包含识别文字。' }
]
export const toolGroups = [...new Set(tools.map(t => t.group))]
type Input = Pick<Task, 'Count' | 'ByKind'>
export function recommend(mode: Mode, t?: Input): Tool | undefined {
  if (!t || !t.Count) return
  const n = t.Count, k = t.ByKind ?? {}, images = k['图片'] ?? 0, pdf = k.PDF ?? 0
  if (k.Office === n) return 'office'
  if (mode === 'archive' && images + pdf === n) return 'qc'
  if (mode === 'hd' && images + pdf === n) return 'ocr'
  if (mode === 'quick') {
    if (images === n) return 'images'
    if (pdf === n) return n === 1 ? 'pages' : 'merge'
  }
}
export function leaf(path: string) { return path.split(/[\\/]/).pop() || path }
export function imageProblem(rows: Pick<Row, 'Path'>[]): string {
  const bad = rows.find(r => !/\.(jpe?g|png)$/i.test(r.Path))
  return bad ? '“' + leaf(bad.Path) + '”不能直接合成 PDF。此工具仅支持 JPG、PNG；请分批或选择其他工具。' : ''
}
// The native scanner groups TIFF, BMP and WebP under 图片 as well;
// validate every page, not just the 100 rows currently on screen.
export async function checkImageBatch(count: number, read: (offset: number) => Promise<Pick<Row, 'Path'>[]>, current: () => boolean): Promise<string> {
  for (let start = 0; start < count; start += 100) {
    const rows = await read(start)
    if (!current() || !Array.isArray(rows) || rows.length !== Math.min(100, count - start)) return '文件清单已变化，请重新选择该批次。'
    const problem = imageProblem(rows)
    if (problem) return problem
  }
  return ''
}
