# 档通 DocTrans 说明书索引

面向使用者与维护者的文档汇总。功能说明书随对应功能维护，改功能时同步改这里
链接的文档；新增说明书时在本表和根目录 `README.md` 的索引中各加一行。

[Windows 打包手册](windows-packaging.md) · 复用已有目录、首次构建与故障排查

## 功能说明书

| 文档 | 内容 | 入口 |
|------|------|------|
| [文档预览](document-preview.md) | PDF/Office 预览路径、DOCX 分页渲染与布局 | 文档管理预览 |
| [转换前质检](preflight-qc.md) | DPI/空白/模糊等检测项、默认阈值、报告 | Electron 页签 |
| [OCR 校对台](ocr-proofreading.md) | 逐行校对、低置信度标色、重建双层 PDF、数据文件 | 校对页 |
| [档案元数据模板](metadata-templates.md) | 模板字段、批量套用/著录、目录导入导出 | 元数据页 |
| [PDF 工具箱](pdf-toolbox.md) | 压缩/加密解密/水印/页码/书签/页面操作参数 | Electron 页签 |
| [全文检索](fulltext-search.md) | Lucene 本地索引（默认）、ES 可选后端、查询语法 | 搜索页、Electron 页签 |
| [文件夹监控](folder-watch.md) | 监控规则、稳定检测、去重、处置与退避重试 | Electron 页签 |
| [OFD 输出](ofd-export.md) | 输入/模式矩阵、文本层来源、产物校验、失败行为 | 转换输出模式 |
| [表格识别转 Excel](table-ocr.md) | 行框聚类、可编辑预览、xlsx/CSV 导出与限制 | 表格识别页、Electron 页签 |
| [授权说明书](license-guide.md) | ECDSA 签名原理、发码、公钥注入、旧码过渡与关闭 legacy | 激活页、发码工具 |
| [Go 版用户说明书](go-user-guide.md) | Go 桌面端全部工具、组件放置、授权、任务中心与已知限制 | Go 版桌面端 |
| [功能对齐清单](feature-parity.md) | Go 版 vs Java/Electron 版逐项对齐状态与关键缺口 | 切换决策 |
| [回滚方案](rollback.md) | Go 版出问题退回旧版的步骤、数据与授权兼容 | 发布/运维 |

## 维护者文档

| 文档 | 内容 |
|------|------|
| [依赖审查](dependency-review.md) | 各 pom/package.json 依赖版本、风险分级与升级优先级 |
| [发布清单](release-checklist.md) | 发版前版本同步、授权密钥、实机验证与 tag 步骤 |
| [../CHANGELOG.md](../CHANGELOG.md) | 版本变更记录（按 PR 归纳） |
| [../README.md](../README.md) | 软件简介、功能清单、安装/卸载与发布说明 |
| [user-guide.md](user-guide.md) | 使用者操作手册（v1.0 基线；新功能以本索引的说明书为准） |
