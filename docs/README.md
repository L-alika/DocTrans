# 档通 DocTrans 说明书索引

当前主维护方向为 **Go + Vue 3 + Wails 的 Windows x64 桌面端**，正式离线发行仍被阻断。本索引区分当前说明、验收约束和旧 Java/Electron 历史资料；旧版命令不用于 Go 版。

## 当前用户说明

| 文档 | 用途 |
| --- | --- |
| [Go 版用户说明书](go-user-guide.md) | 安装候选状态、选文件、三种模式、任务中心、授权、组件与已知限制 |
| [Go 桌面端说明](../desktop/README.md) | 实际工具参数、操作流程、组件布局、开发构建 |
| [本地转换方案](desktop-conversion-presets.md) | 保存和复用经过校验的工具参数 |
| [PDF 页码](desktop-page-numbers.md) | 预览、范围和连续页脚编号 |
| [扫描 PDF 压缩](scan-pdf-compression.md) | 结构优化与受限的扫描图像有损压缩 |
| [PDF 视觉对比](pdf-visual-comparison.md) | 静态可见差异核对，不等于全文一致性校验 |
| [文字层核对](desktop-text-review.md) | 查看已有 PDF/OFD 文字，不重新 OCR |
| [交付核对清单](task-delivery-manifest.md) | 核对当前批次产物与回执 |
| [安全退出](desktop-safe-exit.md) | 停止新任务、等待后台工作和保存任务状态 |

## 当前维护者说明

| 文档 | 用途 |
| --- | --- |
| [项目 README](../README.md) | 当前版本定位、真实开发入口和发行限制 |
| [Go 版发布流程（有阻断）](release-process.md) | 版本注入、许可、签名、未来正式离线验收 |
| [安装器只读预检与发行硬锁](../desktop/installer/README.md) | 载荷与批准清单，当前禁止正式打包 |
| [私有版本槽与升级事务](../desktop/internal/installplan/README.md) | 合成回归，非正式 Windows 安装器 |
| [稳定数据根与启动互斥](../desktop/internal/datadir/README.md) | 应用侧绑定、旧数据防丢和剩余适配缺口 |
| [PDFium 与包装层许可记录](third-party/pdf-render/README.md) | 锁定原文、链接清单/再分发未决项 |
| [开发候选数据保全与回滚边界](rollback.md) | 不覆盖真实目录，不跨版直接复制持久状态 |
| [Go 离线发码工具](../tools/license-issuer/README.md) | 授权方本机签发与密钥保管，不在用户机或 CI 执行 |
| [CHANGELOG](../CHANGELOG.md) | 历史与未发布变更 |

## 历史资料：旧 Java/Electron 版及旧对齐记录

以下资料保留供旧版兼容性和实现对照，包含曾使用的 Web 界面、Lucene/ES、旧授权和旧打包路径。**不代表当前 Go 功能状态，也不是可执行的当前安装、升级、迁移或发版教程。** 不执行旧命令或覆盖现有用户数据；当前操作以本页上半部分为准。

| 文档 | 内容 |
| --- | --- |
| [旧版系统说明](legacy-product-guide.md) | 原 v1.3.0 根 README 的历史说明 |
| [旧版 Windows 打包手册](windows-packaging.md) | Maven/Electron 打包及旧版故障排查 |
| [旧版发布清单](release-checklist.md) | 历史版本、tag 与 CI 流程，不用于当前发行 |
| [旧版用户操作手册](user-guide.md) | v1.0 基线 |
| [文档预览](document-preview.md) | 旧 PDF/Office 预览路径与布局 |
| [转换前质检](preflight-qc.md) | 早期检测项及阈值；当前 Go 参数参照桌面说明 |
| [OCR 校对台](ocr-proofreading.md) | 旧 OCR 校对与文字层重建 |
| [档案元数据模板](metadata-templates.md) | 旧模板字段和著录 |
| [PDF 工具箱](pdf-toolbox.md) | 旧工具、参数与限制 |
| [全文检索](fulltext-search.md) | 旧 Lucene/ES 检索 |
| [文件夹监控](folder-watch.md) | 旧监控与处置规则 |
| [OFD 输出](ofd-export.md) | 早期输入/模式和校验说明 |
| [表格识别](table-ocr.md) | 早期表格聚类与预览说明 |
| [授权说明](license-guide.md) | 签名与旧码历史；当前激活及发码入口以 Go 说明为准 |
| [依赖审查](dependency-review.md) | 旧 pom/package.json 依赖审查 |
| [功能对齐快照](feature-parity.md) | 第十一阶段历史对照，非当前功能或发行验收结论 |
