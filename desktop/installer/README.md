# Windows 离线载荷核对（禁止发行）

本候选仅保留只读预检与合成载荷测试。PowerShell 非预检模式与直接编译 NSIS 均阻止构建。实际安装、升级、卸载、修复和运行时目录权限变更均未接入发行入口。基线的旧安装逻辑不能保证同名文件归属和失败恢复，禁止用于发行。

### PDFium 与依赖审批文件

[源码和原文核对记录](../../docs/third-party/pdf-render/README.md)列出已知归属、上游指纹和未决项。`NoticesDir` 下使用 UTF-8 JSON。以下文件在安装后也可查看。

1. `pdfium-release.json` 的 `wasmSHA256`、`wasmGitBlob`、`engineRevision`、`source` 逐字匹配仓库 `7309-sources.json`。`engine` 和 `components` 是非空数组，成员为 `id`、`file`、`sha256`。文件名固定 `pdfium/<id>.txt`，内容按索引的原文或指定头部核对。`engine` 放引擎，`components` 覆盖全部 candidate 和实际采用的 conditional。其余 conditional 在 `excluded` 中逐项写 `id`、`reason` 和构建证据出处。禁止重复、跨角色替代或仅用包装层声明。证据不足时维持阻塞。
2. `offline-release.json` 的 `dependencies` 数组按组列 `group`、`version`、`source`（HTTPS 官方来源）和 `notices`（`dependencies/<group>/` 内非空 .txt 或 .md 相对路径数组）。必备组为 `python`、`rapidocr`、`onnxruntime`、`numpy`、`opencv`、`models`、`libreoffice`、`webview2`、`webview2-loader`、`go`、`frontend`、`nsis`。组合清单必须展开到各实际依赖和权重。WebView2 版本须为规范四段十进制产品版本，每段 0–65535，首段非零，不补前导零。检查器不会执行载荷：从 x64 `msedgewebview2.exe` 和 `msedge.dll` 的 PE 版本资源读取数值 ProductVersion，分别与清单精确比对，暂存副本亦复核。不同语言的数值版本不能矛盾。它不使用文件名、FileVersion 或本地化字符串猜版本；`WebView2Loader.dll` 是独立依赖，不要求与浏览器同版。审核每项出处、可再分发性和附带义务，包括源码提供、补丁、商标、字体与数据文件。检查器无法替代这部分审查。
3. `offline-release.json` 的 `files` 是完整路径到小写 SHA-256 的对象，路径以 `ocr/`、`libreoffice/`、`webview2/`、`third-party/` 开头，包含其他清单、声明和自动加入的 `third-party/wrappers/go-pdfium-MIT.txt`、`third-party/wrappers/wazero-Apache-2.0.txt` 与 `third-party/wrappers/wazero-NOTICE.txt`。三份原文均从对应锁定上游版本固定 SHA-256，少项、被替换或换行字节漂移都阻断；不能用审批清单自身的哈希替代原文核验。只排除该 JSON 自身。采用发行机实际字节，避免 Git 自动换行造成漂移。保持源文件只读。检查完材料后须经单独代码审查，才能将此 JSON 原始字节的 SHA-256 固定到仓库。复制后逐项复核。
4. 此锁只覆盖输入载荷和声明，构建后的应用与签名需另存指纹。产品验收、签名和发布需单独授权。不能用手写的占位声明、跳过检查的测试包或已有系统组件代替验收。


## 后续验收

字节清单和 PE 数值产品版本吻合，不证明签名可信、第三方许可齐备、选定运行时实际加载或界面可以操作。WebView2 私有目录检查会拒绝外部覆盖参数、部分策略及链接。正式适配前须记录实际选定的 Fixed Version（当前没有经过验收的版本）。须先对来源明确的原版 x64 固定包独立核对这两个文件的数值产品版本；无法读取或不一致时保留阻断，不用开发机的 Loader 或系统浏览器样本代替。然后在干净断网 Windows 10 和 11 分别验证：

- 按所选版本的官方要求验收权限。对自行解包管理的 **v159 及以上**，参见 [Microsoft 159 版本说明](https://learn.microsoft.com/en-us/microsoft-edge/webview2/release-notes/runtime/159#breaking-change-required-acl-setup-for-app-managed-webview2-fixed-version-runtimes-on-windows)：两个系统均要在首装、运行时更新（每个新版本槽）和修复后，核对私有 runtime 目录及子项对 `S-1-15-2-1`、`S-1-15-2-2` 的继承读取/执行权限，保留其余既有权限。范围不是应用根、用户数据、系统 Evergreen 或受 Windows 管理的包。当前未执行任何权限变更；若所选安装模式无法满足条件，保持阻断，不降低沙箱限制。
- 使用普通用户在断网状态打开可见主界面，记录实际浏览器进程的可执行路径和版本是否在当前私有槽中。选择合成文件，通过 Vue → Wails/Go 完成一次转换并独立读回输出。升级和修复后对新槽重做；私有组件缺失时应提示修复且不回退系统 Evergreen。仅列文件、打开隐藏窗口或单测 OCR/Office 不替代这些结果。
恢复安装器前需独立验证文件归属、同名用户文件与快捷方式保护、并发替换、锁定、空间不足、中途终止后的恢复和旧版本迁移。需在干净的离线 Windows 10/11 上覆盖安装、启动、真实 OCR 与 Office、升级、卸载和保留数据重装。仅审核清单不能解除构建限制。

运行 Node 测试可核对合成载荷与构建阻止条件。安装器相关静态断言无法替代 Windows 执行结果。
