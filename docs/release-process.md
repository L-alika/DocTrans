# 版本号与发布流程（Go 版）

适用于 Go/Wails 桌面端。旧版 Electron 发布流程见
[release-checklist.md](release-checklist.md) 与
[windows-packaging.md](windows-packaging.md)，Go 版正式接棒前两套并存。

## 语义化版本

- 格式 `主版本.次版本.修订号`（semver.org），如 `1.4.0`；开发构建
  带预发布后缀，如代码内默认 `1.4.0-dev`，预发布版低于同号正式版。
- 主版本：不兼容变更（数据格式、授权格式不兼容）；次版本：新功能
  （每个阶段完成通常升次版本）；修订号：修复。
- 唯一来源：构建时注入。`desktop/build.ps1 -Version 1.4.0` 通过
  `-ldflags -X doctrans/desktop/internal/core.AppVersion=1.4.0` 写入，
  安装包文件名 `DocTrans-Setup-1.4.0.exe` 与卸载注册版本与之一致。
  源码内默认值（`license.go` 的 `AppVersion`）只作开发标识。
- 建议下一正式版为 `1.4.0`（承接旧版 1.3.0）；是否直接升 `2.0.0`
  宣告 Go 版接棒，待拍板。

## CHANGELOG 规范

- 文件 `CHANGELOG.md`，格式参考 Keep a Changelog：`新增功能 / 优化 /
  安全 / 修复 / 升级注意`。
- 未发布内容写在 `## [Unreleased]` 下；发布时改标题为
  `## [1.4.0] - YYYY-MM-DD` 并新建空的 Unreleased。
- 每条写清用户可感知的变化与限制（未实机验证、组件缺失行为等），
  不写内部重构流水账；授权/数据迁移等升级注意必须单列。

## 更新机制

- 客户端「授权与更新」页检查更新：拉取发布方托管的 `update.json`
  （HTTPS），比较语义化版本，有新版时提示并展示说明；用户确认后
  下载安装包并校验 SHA256，校验不符删除文件。**不静默安装、不强制
  升级**，下载后由用户退出程序手动运行安装包；检查/下载失败不影响
  当前版本使用。
- 更新源地址可配置（界面填写，存数据目录 `update.json`，或环境变量
  `DOCTRANS_UPDATE_URL`）。默认不内置地址，发布渠道（自有服务器 /
  GitHub Releases 等）待拍板后填入或写进发布说明。
- `update.json` 格式：

  ```json
  {
    "version": "1.4.0",
    "url": "https://<发布主机>/DocTrans-Setup-1.4.0.exe",
    "sha256": "<安装包 SHA256 十六进制>",
    "notes": "本版更新说明",
    "publishedAt": "2027-01-01"
  }
  ```

## 发布检查清单

### 构建前

- [ ] 版本号确定，`CHANGELOG.md` 本版条目齐全，升级注意写明。
- [ ] 授权：正式公钥已注入（`DOCTRANS_LICENSE_PUBLIC_KEY` 环境变量），私钥离线保管、未入库/未随包；
      用正式私钥给测试机发码并激活成功。存量旧码（V2、MAC 绑定）
      抽测可激活；旧版 AES 码确认已停用并有换发说明。
- [ ] 完整私有 OCR/模型、LibreOffice、Fixed Version WebView2 与 PDFium 引擎/组件许可已核对。载荷按
      `desktop/installer/README.md` 清单组装，模型不是 LFS 指针，
      第三方许可文件齐全。

### 构建与打包（Windows）

- [ ] `go test ./...`、`go vet ./...`（含 `GOOS=windows`）全过；
      前端 `npm run build` 通过；Node 静态测试通过。
- [ ] `desktop\installer\build-installer.ps1 @components -CheckOnly` 通过后，再执行正式构建（参数见安装器 README），
      记录安装包 SHA256；确认未把私钥/用户数据打进包。
- [ ] 代码签名：有证书时设置 `DOCTRANS_SIGN_CERT_THUMBPRINT`，
      exe 与安装包均 `signtool verify /pa` 通过且带时间戳；
      无证书时发布说明明示未签名（接入点见 installer README）。

### 实机验证（干净 Windows，未验证项不要带病发版）

- [ ] 安装：默认目录与自选目录（含中文/空格/非 C 盘）均可装，
      开始菜单/桌面快捷方式、卸载列表可见。
- [ ] 升级：旧版数据目录迁移（授权/模板/著录）后可用、不覆盖新数据；
      覆盖安装保留 `DocTrans-Go-Data`。
- [ ] 卸载：交互/静默均保留用户数据和非安装清单中的文件；
      重装到同目录数据可继续用。
- [ ] 授权：试用期、激活、到期、换机不匹配、未授权限制（转换受限、
      数据可读）逐项核对。
- [ ] 更新：update.json 指向新版时提示正确，下载校验和不符时拒绝，
      断网检查失败不影响使用。
- [ ] 核心转换冒烟：图片/PDF/OCR/OFD/Office/质检/著录/任务中心各一例。

### 发布

- [ ] 安装包与 `update.json` 上传发布渠道，SHA256 与清单一致，
      本地下载复核哈希。
- [ ] 发布说明引用 CHANGELOG 本版条目，写清升级注意与已知限制
      （未签名、组件分发、实机验证范围）。
- [ ] 打 tag `v<版本>`；发布后 CHANGELOG 标题改为实际日期。
- [ ] 回滚方案：保留上一版安装包与 update.json 备份，必要时把
      update.json 指回旧版（客户端只提示不强制，用户可自行降级
      安装，数据目录保留）。
