# 档通 DocTrans

面向档案数字化、办公文档和扫描件的本地 Windows 桌面工具。当前维护方向为 **Go + Vue 3 + Wails，Windows x64**；以单机使用、原件安全、简单操作和可核查的输出为目标，不要求用户部署 Java 服务或 Web 系统。

> **当前为 Go 开发候选（默认版本 `1.4.0-dev`），尚无通过干净 Windows 10/11 离线安装、升级和卸载验收的正式安装包。正式发行被锁定。** 开发 EXE、不完整便携目录、源码合并、合成测试和交叉编译结果均不等于正式离线安装包。旧版 `DocTrans-Setup-1.3.0.exe` 是 Java/Electron 产品，不能用来覆盖 Go 安装或代替当前正式包。

## 用户从这里开始

- [Go 版用户说明书](docs/go-user-guide.md)：选文件、选工具、保存结果、授权、数据管理。
- [工具与组件详细说明](desktop/README.md)：支持格式、限制、组件检查和从源码构建。
- [说明书索引](docs/README.md)：当前功能说明、维护者文档及旧版资料。

三种模式会按当前文件类型推荐工具，仍由用户确认实际处理方式、参数和保存位置：

| 模式 | 适用工作 |
| --- | --- |
| 快速转换 | 图片合成 PDF、PDF 页面整理/合并、Office 导出等，不主动进行 OCR |
| 高清转换 | 扫描件生成可搜索 PDF，Office 导出保留原有文字 |
| 档案专业 | 扫描质量检查、按需生成 OFD、档案著录 |

已接入的实用能力（实际输入限制与组件要求见用户说明书）：

- **PDF 整理：** 合并、正反面扫描交错合并、拆分、缩略图排序/旋转/提取/删除、逐页导出图片、页码、结构优化及符合条件的扫描图像有损压缩。
- **转换及核对：** 图片处理、扫描件 OCR 双层 PDF、单层/双层 OFD、Office 导出、表格识别、转换前质检、PDF 视觉对比和已有文字层核对。OCR/表格识别/双层输出依赖本机 OCR 运行时及模型，Office 依赖 LibreOffice；组件缺失或不支持的文件应明确提示失败。
- **文件与批次：** 转换方案、本地任务中心、监控目录、本地全文检索、档案著录与目录导入导出、产物交付核对。全文索引在本机，不需要 Lucene/Elasticsearch 服务。

### 数据与结果

转换产物另存至独立输出位置，不覆盖源文件；签名、加密、复杂交互及损坏文档存在限制，拒绝处理时请保留原件，不应把可视副本当作原有签章/文字层的认证副本。监控保留原件，不自动删除或移动源文件。交付前仍请核对页数、顺序、文字和可见版面。

**当前监控使用边界：** 选用相互独立、实际物理的源目录、输出目录与归档目录。不要监控应用数据目录或其父目录，不使用符号链接、Windows 目录联接或路径重定向来关联这些目录。相关路径防回流的专项改进尚未通过 Windows 验收并合入；这些配置可能出现产物回流、重复转换，请暂时避免。

平铺开发包默认使用 EXE 旁的 `DocTrans-Go-Data`（授权、任务、方案、模板、索引等均在其中）。先退出程序，再备份整个数据目录；不要将旧 Java/Electron 的 `data`、`.pdfutil` 或任务文件直接复制覆盖 Go 数据。显式旧版数据导入应先预检、核对逐项回执，不修改来源。稳定数据根及后续版本槽关联见[应用侧数据目录契约](desktop/internal/datadir/README.md)，不是已完成的生产安装/迁移适配器。

## 开发者：从源码验证

在独立、可写的源码工作目录中准备 Windows x64、Go 1.23（或兼容更新版本）、Node.js 22、npm 和 PowerShell。首次准备 Go/npm 依赖需要网络；这是构建机要求，不是终端用户安装依赖的要求；无需全局安装 Wails。现有未提交改动请先独立备份或提交，不要强制重置、清理未跟踪文件或覆盖现有安装目录。

从仓库根目录执行当前 Go/Wails 开发构建：

```powershell
.\desktop\build.ps1
```

脚本构建 `frontend/`，更新/清空其目标 `desktop/dist`，运行 Go 内部单元测试，输出 **`desktop/out/DocTrans-PDF-x64.exe`** 及 SHA256。必要时可使用 `-CleanInstall` 重建项目 npm 依赖。不要把用户文档、数据目录或现有安装放在构建输出目录。开发构建不打正式安装包，不启动 Electron、Maven 或 GitHub Actions；未注入正式授权公钥时为不限制授权的开发测试构建，不是可发行产品。

本地组件准备与开发联调见 [desktop/README.md](desktop/README.md)。仅使用可信的开发测试 EXE 和独立合成文档/输出位置；程序旁的私有组件缺失时，开发模式可能使用已有系统组件，这不能证明完整离线运行。源码发布/CI 与实机安装不得用测试包代替。

## 正式离线安装：当前阻断

目标是一个自带 Fixed Version WebView2、OCR 运行时/模型、LibreOffice 等必要组件的 Windows x64 安装包，由用户选择本机专用安装路径，注册可见卸载入口，升级/卸载保留授权、数据及非安装清单中的文件，不修改系统或用户环境变量或全局安装依赖。

现在不能执行该流程：

1. [安装器预检与许可清单](desktop/installer/README.md) 尚有待审核的实际 PDFium 7309 组件链接清单、再分发许可及其他私有载荷验收；`release-lock.json` 的批准值为空。
2. `desktop/installer/build-installer.ps1` 仅保留 `-CheckOnly` 只读预检模式，非预检调用直接阻断；`DocTrans.nsi` 也阻断编译。预检和合成测试不是安装/升级/卸载测试。
3. [独立版本槽/升级事务协议](desktop/internal/installplan/README.md) 仍缺生产 Windows 适配器、权威启动器及真实恢复/卸载验证。须在干净断网 Windows 10/11 上完整验收，并单独获得正式发行批准。

具体门槛参阅 [Go 版发布流程](docs/release-process.md)。不通过修改上述锁、手写审批材料、执行旧安装器、推送 tag/触发 CI 或安装全局依赖绕过。

## 历史 Java/Electron 版本

旧 `electron-app/`、Java/Maven 模块、`bin/run.bat`（旧 Java Web）、`bin/clean.bat`（Maven clean）、`bin/package.bat`（跳过测试打包旧 JAR）以及 npm `build:win` / `pack:fast` / `pack:portable` / `pack:release` 都是历史实现；它们不是当前 Go 构建或发行入口。根 `package.json` 也没有这些打包命令。当前工作不要运行这些旧脚本，不要将旧安装器试在已有程序或真实用户数据上。

历史资料为兼容性核对保留，**不作为当前安装或迁移教程**：[旧版系统说明](docs/legacy-product-guide.md) · [旧版 Windows 打包手册](docs/windows-packaging.md) · [旧版功能对齐快照](docs/feature-parity.md)。

[CHANGELOG.md](CHANGELOG.md) 记录历史与未发布变更。
