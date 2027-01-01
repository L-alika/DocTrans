# 历史归档：Java/Electron 发布清单

> **旧版历史流程，不是当前发版清单。** 下方 tag、GitHub Actions、Maven/Electron 打包和卸载验收步骤不能用于当前 Go 版，不要执行旧 CI/发布指令或覆盖安装。当前以 [Go 版发布流程](release-process.md) 和 [安装器发行阻断](../desktop/installer/README.md) 为准。源码合并或开发测试通过不表示可以发布。

档通 DocTrans 的 Windows x64 安装包为 `DocTrans-Setup-<version>.exe`。构建方法见 [Windows 打包手册](windows-packaging.md)。

以 v1.2.0 为例：已升版、未打 tag。打 tag 前逐项确认，完成后推送同名 tag
（如 `v1.2.0`）或在 GitHub Actions 手动运行 Release 工作流，CI 在 Windows
构建发布产物并发布到 Releases（附 `SHA256SUMS.txt`）。

## 1. 版本号同步

- [ ] `electron-app/package.json` 的 `version` 为目标版本（发布唯一来源，
      tag 与之不一致时 Release 工作流会失败）。
- [ ] `application.yml` 的 `pdfutil.version`、
      根 `package.json`、README 页脚与之相同。
- [ ] 两个 `package-lock.json` 根 version 已同步（在对应目录跑
      `npm install --package-lock-only` 后确认 diff 只有版本字段）。
- [ ] `CHANGELOG.md` 有本版条目，且升版后合并的 PR 已补进条目
      （v1.2.0 升版在 #27，#28–#30 需包含在内）。
- [ ] Maven 模块版本（4.8.2）与产品版本是两套编号，不随产品升版改动，
      除非有意调整构件命名。

## 2. 授权（ECDSA）

- [ ] 发码方已在本地生成 ECDSA 密钥对，私钥离线保管、未进入仓库/打包产物。
- [ ] 公钥已注入配置/打包（环境变量或打包配置），新装机器激活 V2 码可用。
- [ ] 存量用户换发计划明确；换发完成后关闭 legacy 双验
      （`PDFUTIL_LICENSE_LEGACY_ENABLED=false`），关闭前确认无存量旧码在用。
- [ ] 旧版 AES 密钥按已泄露处理，不在任何文档/提交中重复其值。

## 3. 实机验证（Windows，未验证项不要带病发版）

- [ ] 确认普通用户可选择非 C 盘目录，C 盘选择被拒绝。含空格和中文路径可以启动。
- [ ] 核对安装、升级和卸载前后系统及用户环境变量，确认既有 Python、Java 和 Office 不受影响。
- [ ] 确认卸载保留 `data` 和手动添加的文件，重新安装后旧记录、授权和结果可用。
- [ ] PP-OCRv6 rapid 引擎真实识别（完整模型）；模型缺失时回退 v5→v4。
- [ ] 本版新功能冒烟：任务中心断点续跑、质检报告、OCR 校对重建、
      元数据导入导出、工具箱六类操作、全文检索重建、文件夹监控
      （先保留处置，再移动处置）、OFD 用主流阅读器打开、表格识别导出
      Excel 打开核对。
- [ ] 在未安装 Java、Python、VC++ 可再发行组件和办公软件的干净 Windows 虚拟机断网验证图片、PDF、Office 转换。构建机的自动检查不能取代此项。
- [ ] 核对随包 DLL、模型及第三方软件授权和许可文件。

## 4. 发布与发布后

- [ ] PR 的 CI（后端 JDK 11 编译 + 前端构建）全绿，Codex/人工评审意见已处理。
- [ ] 推送 tag 后确认 Release 产物齐全：离线安装包 + `SHA256SUMS.txt`，
      本地下载校验哈希一致。
- [ ] Release 说明引用 `CHANGELOG.md` 本版条目，写清升级注意
      （授权换发、已知限制）。
- [ ] 发布后把 `CHANGELOG.md` 本版标题改为实际发布日期。
