# 正式安装器（NSIS，Go 版）

`DocTrans.nsi` 是 Go 版的正式安装脚本，`build-installer.ps1` 负责组装
载荷、编译安装包、算校验和。旧版 Electron 安装器仍在
`electron-app/installer.nsh`，两者互不影响。

> 本仓库的云电脑没有 NSIS（无 `makensis`），脚本只做了静态自检
> （`tests/installer-go.test.cjs`），**没有实际打出安装包**。首次正式
> 打包必须在 Windows 上跑通并实机验证安装/升级/卸载全流程。

## 安装行为

- 每用户安装（`RequestExecutionLevel user`，无需管理员），默认
  `%LOCALAPPDATA%\Programs\DocTrans`，安装向导可改任意可写目录
  （含非 C 盘；不再像旧版那样禁止 C 盘）。
- 组件页：主程序必选，桌面快捷方式可选；开始菜单建「档通 DocTrans」
  文件夹（含卸载快捷方式）。
- 卸载信息写入 `HKCU\...\Uninstall\DocTrans-Go`，在 Windows
  「已安装的应用」可见（名称/版本/发布者/大小/图标）。
- 用户数据在 `<安装目录>\DocTrans-Go-Data`（授权、模板、著录、任务、
  索引、偏好）。卸载默认保留，弹窗选「是」（默认按钮为「否」）才删；
  静默卸载（`/S`）永远保留。升级覆盖安装不触碰数据目录。
- 卸载只删程序文件与快捷方式；安装目录与注册记录不一致时拒绝执行；
  程序运行中卸载会停下提示先退出，不强杀进程。

## 安装包内容清单

`build-installer.ps1` 组装 `desktop/out/payload/` 后交给 NSIS：

| 载荷路径 | 来源 | 必需 |
|---|---|---|
| `DocTrans.exe` | `desktop/out/DocTrans-PDF-x64.exe`（build.ps1 产物，注入版本号与授权公钥） | 是 |
| `README.md` | `desktop/README.md` | 是 |
| `ocr/rapidocr_service.py`、`ocr/rapidocr_wrapper.py` | 仓库 `scripts/` | OCR 需要 |
| `ocr/python/` | 便携 Python 运行时（含 rapidocr-onnxruntime 等依赖） | OCR 需要 |
| `ocr/models/` | PP-OCR 模型（v6 优先、v5/v4 回退；注意 Git LFS 指针不是模型） | OCR 需要 |
| `ocr/dict/` 等字典文件 | 随模型一并放置（如有） | 按模型 |
| `libreoffice/program/soffice.exe` 等 | LibreOffice 便携版整目录 | Office 转换需要；也可依赖用户系统安装的 LibreOffice |

组装命令示例（Windows PowerShell）：

```powershell
$env:DOCTRANS_LICENSE_PUBLIC_KEY = '<license-public.txt 内容>'
.\desktop\installer\build-installer.ps1 -Version 1.4.0 `
  -OcrDir D:\stage\ocr -LibreOfficeDir D:\stage\libreoffice
```

不给 `-OcrDir`/`-LibreOfficeDir` 也能打包，脚本会明确警告，装好后对应
工具会提示组件缺失及放置方法，不会假装可用。脚本拒绝把
`license-private*`、`license.dat`、试用/机器码文件或
`DocTrans-Go-Data` 打进安装包。OCR 运行时与 LibreOffice 的分发方式
（随包体积、许可）仍待拍板，见 `docs/release-process.md`。

直接用 makensis 也可以：

```powershell
makensis /DAPP_VERSION=1.4.0 /DPAYLOAD_DIR=..\out\payload DocTrans.nsi
```

产物 `DocTrans-Setup-<版本>.exe` 生成在本目录，脚本同时打印 SHA256 和
更新清单（update.json）示例。

## 代码签名（接入点，未完成）

当前无证书，安装包与 exe **未签名**，Windows SmartScreen 会警告。
接入方式已预留在 `build-installer.ps1`：设置环境变量
`DOCTRANS_SIGN_CERT_THUMBPRINT`（证书已装入本机证书库）后，脚本会对
`DocTrans.exe` 和安装包依次执行并验证：

```powershell
signtool sign /sha1 <证书指纹> /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 <文件>
signtool verify /pa <文件>
```

- 证书类型：OV 代码签名证书即可（SmartScreen 信誉需积累下载量）；
  EV 证书信誉即时生效但需硬件令牌、成本高。2023 年后 OV/EV 私钥
  都必须在硬件令牌或云 HSM 中，signtool 通过令牌中间件调用。
- 时间戳（`/tr` + `/td SHA256`）必须带，证书过期后已签文件仍有效。
- 签名在打包机上做，私钥/令牌不进仓库、不进 CI 明文变量。
- 买哪种证书、走哪家 CA 待拍板；在此之前发布说明须写明未签名。

## 语法自检（无 NSIS 环境）

```bash
node --test tests/installer-go.test.cjs
```

校验脚本含目录选择、组件、卸载注册、数据保留、静默卸载保留等关键
指令，且 Section/Function 配对。它不能替代 makensis 编译与实机验证。
