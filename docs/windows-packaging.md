# 历史归档：DocTrans Java/Electron Windows 打包手册

> **仅供历史查阅，下方步骤不适用于当前 Go/Wails 产品。** 本文包含旧 JAR、旧 Electron 打包脚本、旧 Setup 覆盖安装及旧数据处置命令；不要直接执行这些命令、覆盖原安装或触发发布。当前应使用 [Go 源码开发说明](../desktop/README.md)，正式离线安装仍由 [安装器硬锁](../desktop/installer/README.md) 阻断；现有数据必须独立备份，不能混用新旧数据目录。以下正文保留作历史记录。

适用于 Windows x64 和 PowerShell 7。下面按项目位于 `D:\projects\DocTrans` 编写，换目录时只改路径。所有命令在本地运行，不会触发 GitHub Actions 或自动发布。

## 从旧版升级数据目录

首次升级请退出档通，备份安装目录的整个 `data` 到其他位置，保留发码电脑上的原密钥对。更新源码并备齐第 3 节的依赖后，在 PowerShell 7 执行以下命令。首次升级需要同时更新后端和桌面端，不能只运行 `pack:release` 或替换 `app.asar`。

```powershell
Set-Location 'D:\projects\DocTrans' -ErrorAction Stop
mvn -B clean package -DskipTests
if ($LASTEXITCODE -ne 0) { throw '后端构建失败' }
Set-Location .\electron-app -ErrorAction Stop
npm run build:win
```

运行 `electron-app\dist\DocTrans-Setup-1.3.0.exe`，选择原安装目录，例如 `D:\Tools\DocTrans`。第一次启动时自动整理下列目录，以下路径均相对于安装目录的 `data`。

| 旧位置 | 新位置 |
|---|---|
| `.pdfutil\license`、`.pdfutil\storage` | `license`、`storage` |
| `data` | `database` |
| `electron`、`appdata` | `cache\electron`、`cache\appdata` |
| `.pdfutil\logs` | `logs\legacy` |
| `config`、`upload`、`output` | 原地保留 |

出现同名文件时会提示路径并停止。保留两份备份，核对内容后将冲突副本移到安装目录外，再重新启动。旧目录中的未知项目存入 `legacy`。升级后核对授权、历史记录、默认输出和一次实际转换，再清理备份。

启动时会检查关键运行文件，清理超过 7 天且带有档通标记的历史临时会话。退出前请等转换结束。卸载默认保留数据，静默卸载也保留。勾选删除并再次确认会永久删除数据目录内的授权、缓存、上传文件、转换结果等。自选的外部输出目录与 `legacy` 不在清理范围内。

## 1. 已经打过包，直接选一种

如果上次已看到 RapidOCR 初始化成功、安装包生成成功，且之后没改源码或依赖，就可以复用 `dist\win-unpacked`。先退出正在运行的 DocTrans。

```powershell
Set-Location 'D:\projects\DocTrans\electron-app' -ErrorAction Stop
npm run
Test-Path .\dist\win-unpacked\DocTrans.exe
```

确认列表中有 `pack:fast`、`pack:portable` 和 `pack:release`，最后返回 `True`。找不到命令看第 2 节，没有现成目录看第 3 节。

| 想要的结果 | 只执行这一条 | 产物示例（v1.3.0） |
| --- | --- | --- |
| 日常测试，快速压缩 | `npm run pack:fast` | `DocTrans-Setup-Fast-1.3.0.exe` |
| 免安装，解压即可运行 | `npm run pack:portable` | `DocTrans-Portable-1.3.0.zip` |
| 正式分发，高压缩 | `npm run pack:release` | `DocTrans-Setup-1.3.0.exe` |

产物都在 `D:\projects\DocTrans\electron-app\dist`，版本号取自 `electron-app/package.json`。三种模式使用同一套程序与模型，压缩方式不影响文档转换质量。快速版用 zlib，通常更快、体积更大。正式版用 LZMA。

**三种都要**时，复制下方整段。它只压缩现有目录，依次执行，遇错就停。

```powershell
Set-Location 'D:\projects\DocTrans\electron-app' -ErrorAction Stop
foreach ($task in 'pack:fast', 'pack:portable', 'pack:release') {
    npm run $task
    if ($LASTEXITCODE -ne 0) { throw "$task 失败，请检查上方日志" }
}
Get-ChildItem .\dist\DocTrans-* -File | Select-Object Name, LastWriteTime, Length
```

不同模式的文件可并存。相同版本、相同模式再次成功会替换旧包，需保留旧包时先另存。不要同时运行两次打包。

## 2. 本地还没有新命令

先检查当前分支与本地修改。根目录也有一个 package.json，但打包命令都在 electron-app 下。

```powershell
Set-Location 'D:\projects\DocTrans' -ErrorAction Stop
git status --short --branch
git branch --show-current
```

如果有未提交修改，请先备份或提交再切换。不要为打包执行强制重置或清理未跟踪文件，避免丢失修改和缓存。工作区干净时，执行下方命令更新主分支。

```powershell
$branch = 'main'
git fetch origin $branch
if ($LASTEXITCODE -ne 0) { throw '获取分支失败' }
git switch $branch
if ($LASTEXITCODE -ne 0) { throw '切换失败，请先处理本地修改' }
git pull --ff-only origin $branch
if ($LASTEXITCODE -ne 0) { throw '更新失败，请检查分支是否分叉' }
Set-Location .\electron-app -ErrorAction Stop
npm run
```

如果之前只临时运行过 `fetch-auto.js`、`stage-local.ps1` 或 `build-local.js`，这些文件不会更新 npm 命令列表。更新后使用本手册的正式命令。

## 3. 新电脑或首次构建

构建机需要 Git 和 Git LFS、JDK 11、Maven、Node.js 和 npm、PowerShell 7、curl.exe。首次准备需要联网，建议给 D 盘留足依赖缓存、解压目录和多个产物的空间。终端用户无需安装这些构建工具。

先在 PowerShell 7 中检查命令是否可用。Maven 输出应显示构建使用的 Java 版本。

```powershell
Get-Command git, java, mvn, node, npm, pwsh, curl.exe -ErrorAction Stop
git lfs version
mvn -version
node -v
```

在已更新的项目中执行下方整段。最后一步只准备好程序目录，之后按第 1 节选择输出格式。

```powershell
Set-Location 'D:\projects\DocTrans' -ErrorAction Stop
mvn -B -DskipTests package
if ($LASTEXITCODE -ne 0) { throw '后端构建失败' }
Set-Location .\electron-app -ErrorAction Stop
npm ci
if ($LASTEXITCODE -ne 0) { throw '安装项目依赖失败' }
npm run fetch-embedded
if ($LASTEXITCODE -ne 0) { throw '离线资源准备失败' }
npm run build:win:dir
if ($LASTEXITCODE -ne 0) { throw '程序目录构建失败' }
```

- `embedded` 缓存 Java、Python、Poppler、LibreOffice、Ghostscript 和构建工具。不要清空该目录。已通过校验的资源可复用。
- Python 离线包保存在 `electron-app/deploy-package`，模型在 `models/rapidocr`，字体在 `electron-app/src/assets/fonts`。脚本通过 Git LFS 恢复缺失文件。
- 需要时脚本自动准备便携 7-Zip、pip 和 NSIS，复用 JDK 自带的 VC++ DLL。不需要另外安装 Visual Studio。首次生成 EXE 时可能还要下载 NSIS。
- `npm run check-embedded` 只做离线检查。它不下载资源，也不代表 Windows 安装测试已经通过。

## 4. 修改代码后重新构建

**只执行 pack 会把旧程序再压一次。** 改了 Java 代码先回项目根目录重新运行第 3 节的 Maven 命令。改了 npm 锁文件需在 electron-app 重跑 `npm ci`。依赖版本变化或资源缺失时先运行 `npm run fetch-embedded`。

在 `electron-app` 中根据目标选一条。下列命令都会重新生成程序目录，运行前请备份曾放入该目录的数据。

| 用途 | 命令 |
| --- | --- |
| 重新生成程序目录，暂不压缩 | `npm run build:win:dir` |
| 重新构建并生成快速版 | `npm run build:win:fast` |
| 重新构建并生成绿色版 | `npm run build:win:portable` |
| 重新构建并生成正式版 | `npm run build:win` |

## 5. 进度、续打与报错

安装包显示检查、压缩和写入三个阶段，百分比按已处理文件数计算。大文件压缩时百分比可能暂时不变，耗时仍会更新。ZIP 创建后还会测试完整性。以当前命令的完成提示和退出状态为准，旧产物存在不能证明本次成功。

| 现象 | 处理方法 |
| --- | --- |
| `Missing script` | 确认当前目录是 electron-app，执行 `npm run` 核对脚本，再看第 2 节。 |
| `index.lock` 或 Git 提示覆盖修改 | 先确认其他 Git 操作已结束，检查 `git status`，保留本地修改。更新失败时不要继续运行旧脚本。 |
| `ECONNRESET`、HTTP 500、curl 28 | 等自动重试结束。仍失败时重跑 `npm run fetch-embedded`，保留缓存和 .part 文件。 |
| 缺少 .whl、.onnx、字体 | 在仓库根目录执行 `git lfs pull`，成功后回到 electron-app 执行 `npm run fetch-embedded`。 |
| 找不到 JAR | 回根目录执行 `mvn -B -DskipTests package`，确认生成 doctrans-admin/target/doctrans-admin.jar。 |
| 提示找不到 vswhere.exe 或要求手装 7-Zip | 先按第 2 节更新到含便携工具的版本。运行库已解压完整时可按下方续打。 |
| 只有压缩失败 | 检查空间、退出占用目标文件的程序，再重跑第 1 节对应命令，无需重编。 |
| 提示 Unexpected packaged path 或存在 data | 先将个人数据备份到项目外，再用第 4 节重建干净目录。不要把授权、日志或用户文件打进分发包。 |

仅当 Electron 和各运行库已解压、失败发生在准备 DLL 或 Python 依赖时，才从该阶段继续。若提示 `Incomplete runtime`，回到第 4 节。

```powershell
Set-Location 'D:\projects\DocTrans\electron-app' -ErrorAction Stop
pwsh -NoProfile -File .\scripts\stage-runtime.ps1 -Resume
if ($LASTEXITCODE -eq 0) { npm run pack:fast }
```

## 6. 交付前验证

1. 绿色版请完整解压到独立可写目录，例如 `D:\DocTrans-Portable`，双击其中的 `DocTrans.exe`。不要直接从压缩包内启动。退出后可备份同目录的 `data`，再移动或删除整个文件夹。
2. 安装版可直接输入完整路径，如 `D:\Tools\DocTrans`。也可以点击“选择文件夹”，选中 `D:\Tools` 后自动补上 `DocTrans`。支持非 C 盘的可写子目录，首次安装请使用新目录或空目录。退出后可在 Windows 已安装的应用搜索「DocTrans 档通」，也可在开始菜单选择「卸载 DocTrans 档通」，或运行安装目录的 `Uninstall.exe`。默认保留 data。请勿混用绿色版与安装版目录。
3. 在测试电脑上断网试跑图片 OCR、PDF 和 Office 转换，核对结果并测试卸载。之前自动化安装测试曾失败，发布前尤其要验证含中文和空格的路径。
4. 在 electron-app 目录执行下方命令查看每个产物的 SHA-256。正式发布另见[发布清单](release-checklist.md)。

```powershell
Get-ChildItem .\dist\DocTrans-* -File | Get-FileHash -Algorithm SHA256
```

## 7. 授权公钥

在发码电脑上保留原密钥对。三种 pack 命令和启动修复脚本会读取项目内 tools/license-generator/license-public.txt，将校验通过的公钥写入 app.asar。不要复制或上传 license-private.txt。打包环境没有公钥时会提示警告，发布前请确认已提供发码公钥。已生成的旧包不会随项目更新。若旧目录仍缺公钥支持，请退出程序，在 electron-app 下运行 `node scripts/refresh-startup.cjs`，确认已更新 win-unpacked 后再打包。测试副本独立保存授权状态。

## Studio 桌面版验收

安装包的主界面从 `electron-app/src/index.html` 加载。工作区调用 `conversion-client.js`，由当前 Java 服务处理任务。`frontend/` 是独立 Vue 设计预览，单独构建它不会更新 EXE。首次升级按本文开头的命令重新生成后端和安装包。后续直接打包会逐项校验主要界面文件与 app.asar，发现不一致时重新运行 `npm run build:win`。

- 在浅色和深色模式下分别选择文件、文件夹，检查待处理列表、输出目录和开始按钮。
- 验证高清模式的搜索文字层、档案专业模式的 PDF / OFD 参数及切回快速模式后的默认值。通过顶部“更多”检查档案著录、质检和文件夹监控。
- 真实发码使用仓库根目录的“生成授权码.bat”。tools/license-admin/index.html 仅用于界面预览。请保留原始密钥对。
