# Windows 离线安装器（Go / Vue / Wails）

面向用户的交付物是 `DocTrans-Setup-<版本>.exe`。用户不应安装 Python、LibreOffice 或浏览器，也不需要改 PATH。以下目录和命令只针对**打包人员**。本仓库不附完整的第三方运行时，也没有把结构自检当作发行验收。

## 1. 先检查载荷，不生成安装包

```powershell
$components = @{
  Version        = '1.4.0'
  OcrDir         = 'D:\DocTransStage\ocr'
  LibreOfficeDir = 'D:\DocTransStage\libreoffice'
  WebView2Dir    = 'D:\DocTransStage\webview2'
  NoticesDir     = 'D:\DocTransStage\third-party'
}
.\desktop\installer\build-installer.ps1 @components -CheckOnly
```

该步骤只需要 Node。它扫描显式传入的目录，不执行其中的程序，不查找系统已安装组件，不修改注册表或系统环境，不下载文件。任一项缺失、结构不符或包含私钥、用户数据、链接、Git LFS 指针模型等，就停止并显示原因。**通过只代表规定的文件结构、代表性文件头和许可文件指纹相符，不代表应用能启动、OCR 能识别、转换质量合格或许可审查完成。**

| 选项 | 请提供的内容 |
|---|---|
| `OcrDir` | 根目录有项目对应的 `rapidocr_service.py` 和 `rapidocr_wrapper.py`；`python/python.exe`、匹配的 Python DLL/标准库及 `Lib/site-packages`（RapidOCR、ONNXRuntime、NumPy、OpenCV 等完整的离线依赖）。`models/` 中至少一对真实检测/识别权重，以及共用分类器。按应用相同的 v6→v5→v4 顺序选择；v6 还需 `ppocr_keys_v6.txt`，v4 需 `ppocr_keys_v1.txt`，不能用 v5 掩盖缺少 v6 字典。|
| `LibreOfficeDir` | 已提取、可移植的完整 x64 程序目录，包括 `program/soffice.exe`、`soffice.bin`、`fundamental.ini` 与 `share/registry/main.xcd`；不接受单个启动器或需另装的 MSI。|
| `WebView2Dir` | Microsoft x64 **Fixed Version** 运行时的完整解包目录，`msedgewebview2.exe` 应当直接位于其根目录，并保留 DLL、ICU、资源包、语言目录等。不是 Evergreen 联网引导程序。|
| `NoticesDir` | 可再分发且已核对版本的组件许可、版权、来源和必要声明，包括 Python/包、OCR 权重、Office、WebView2 和 PDFium。不要放入用户文件、证书/private keys 或备用外部程序。|

正式版将 `webview2` 固定在 `DocTrans.exe` 旁，Wails 的运行时版本检测和实际创建窗口都使用此目录；缺失时提示修复，不改用系统浏览器。本地开发构建只有在这个目录完全不存在时，才可使用已有系统运行时。项目不改系统 PATH，不自动下载安装 WebView2。Windows 10 上 Fixed Version 120+ 可能需要运行时文件夹具备特定读取/执行权限，须按 [Microsoft 发行说明](https://learn.microsoft.com/en-us/microsoft-edge/webview2/concepts/distribution) 在干净环境确认，不满足就**暂缓发行**，不要通过运行用户环境安装脚本来掩盖问题。

### PDFium 对应版本的必要材料

第 12 阶段的 `go-pdfium v1.15.0`、`wazero v1.9.0` 包装层许可从仓库自动放入 `third-party/wrappers/`。它们**不能**代替内嵌 PDFium 引擎和其组件的声明。

在 `NoticesDir` 准备 `pdfium/` 下的正式上游原文，和 UTF-8 的 `pdfium-release.json`，包含：

- `wasmSHA256`：必须与内嵌 `webassembly/pdfium.wasm` 的 `8238cc928fcf638751f409cce2417ba33a265e8462e9502bb9d29ef4a01c5eaf` 一致；升级依赖后重新核对，不复用旧清单。
- `engineRevision`：字符串 `7309`；`source`：对应可核对的 HTTPS 上游来源。[go-pdfium PR #240](https://github.com/klippa-app/go-pdfium/pull/240) 明确将 WASM 更新到 PDFium 7309 / Emscripten 4.0.11；[加入该 WASM 的提交](https://github.com/klippa-app/go-pdfium/commit/8b19aa6594776d77ea4867fdd7e40835fe6bcbff) 属于此 PR。这确认构建号与包装层内的文件，不等于各内置库的版本和许可已经全部核对。
- `engine` 和 `components`：两个非空数组，条目格式均为 `{"file":"pdfium/<原文文件名>","sha256":"<原文 SHA-256>"}`，可以列出多份。文件名由发行人按真正上游材料填写。检查器验证路径、存在性与每份文本的指纹，不会生成/猜测许可或证明清单完备。当前缺完整核对材料；**不应生成正式包**。其他组件的完整许可仍由发行人独立检查；结构通过不代替此检查。项目自身的 MIT 原文从仓库根目录复制为 `LICENSE.txt`，安装后可直接查看。

## 2. 构建、安装与卸载边界

在经过许可核对、已经成功离线跑过真实转换的 Windows x64 打包机上，配置正式**公钥**，用同一条 PowerShell 命令去掉 `-CheckOnly`。需要 Go、Node 和 NSIS 3（可指定 `-Makensis <完整路径>`），不使用 Java/Electron 交付。程序和安装器的签名仍是显式配置：设置 `DOCTRANS_SIGN_CERT_THUMBPRINT` 才调用 signtool 签名/验证；没有证书时明确输出未签名。不要把私钥放入载荷。结果在本目录；不会覆盖已有同版本安装包。目录选择无效时先说明原因，不必等到开始复制。每次在独立临时目录组装，只清理本次创建的构建目录。

- 每用户安装，可选本机可写的专用目录（例如 D 盘中文/空格路径），拒绝盘符根目录、网络共享、重解析点和首次安装目标中的其他文件；保留的数据目录允许同路径重装。原位置升级，如要换目录先卸载并自行保留/迁移数据。
- 主程序及离线组件必选；桌面快捷方式可选；提供开始菜单卸载入口和当前用户“已安装的应用”记录。
- 卸载只按该版本嵌入的文件清单移除运行时，反向清理空目录；**交互和静默卸载均保留用户数据和非清单文件**。如确需清理 `DocTrans-Go-Data`，请先自行备份并单独操作。为避免删除个人文件，历史版本遗留且不属于当前清单的文件不会递归清扫。
- 正式验收需在独立的干净 Windows 10/11、断网且无系统 Python/Office/可用系统 WebView2 的环境中：分别验证自选目录安装、启动、中文 OCR 实际识别、Office 实际转换、同路径升级和卸载/重装。对照 PATH、注册表卸载入口、已有文档与用户数据；只允许预期的当前用户卸载登记。文件结构测试和旧安装里已有的便携组件都**不能替代**此项。

工程回归：`node --test tests/installer-go.test.cjs tests/installer-payload.test.cjs`；在 `desktop` 下运行 `go test ./internal/fixedwebview`。使用合成目录，不执行安装或卸载。
