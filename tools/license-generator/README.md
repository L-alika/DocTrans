# 离线授权码生成器（ECDSA 签名版）

旧版授权码为 AES 对称加密，密钥曾硬编码在公开仓库中，视为已泄露、任何人可伪造。
新版改为 ECDSA P-256 非对称签名：私钥只在发码方本地，客户端只内嵌/配置公钥验签。

## Windows 日常使用

双击仓库根目录的 `生成授权码.bat`。首次使用且从未签发过授权码，点击“首次创建密钥”，然后输入 MAC 地址和有效天数（0 表示永久）。点击“生成授权码”后，点击“复制授权码”。修改设备或期限后需重新生成。以后双击会复用私钥。若以前发过码，请选择“取消”并恢复原密钥。已有公钥却缺少私钥时，脚本会停止以防误换密钥。新密钥对应的公钥仍需配置到客户端，详见下文。

脚本优先使用打包目录中的 Java，然后检查 JAVA_HOME、PATH 和常见安装位置。直接运行源码，无需手动编译，不修改系统环境变量。旧的 class 文件无需删除。

在 PowerShell 中也可直接从仓库根目录执行以下命令。

```powershell
Set-Location .\tools\license-generator -ErrorAction Stop
$bin = '..\..\electron-app\dist\win-unpacked\runtime\jdk\bin'
& "$bin\java.exe" '-Dfile.encoding=UTF-8' -cp $bin LicenseGenerator.java
```

已有授权体系时请使用原有私钥，不要重新生成密钥对。生成器的工作目录应为本目录，以便找到本地私钥。

## 首次使用：生成密钥对

```bash
cd tools/license-generator
javac LicenseGenerator.java
java LicenseGenerator keygen
```

生成 `license-private.txt`（私钥，已被 .gitignore 排除）和 `license-public.txt`（公钥）。

**私钥保管**：不要提交仓库、不要发给用户、不要放进安装包；建议离线备份。
私钥泄露后须重新生成密钥对、更新客户端公钥，已发授权码随之失效需换发。

## 配置客户端公钥

把公钥内容填入 `application.yml` 的 `pdfutil.license.public-key`，
或环境变量 `PDFUTIL_LICENSE_PUBLIC_KEY`，再打包分发。未配置时新版授权码无法校验。

## 发码

```bash
java LicenseGenerator AA-BB-CC-DD-EE-FF 365   # 365 天
java LicenseGenerator AA-BB-CC-DD-EE-FF 0     # 永久
java LicenseGenerator                          # 交互输入
```

授权码格式 `V2.<载荷>.<签名>`，约 210 字符，整段复制给用户激活。

## 旧码过渡与关闭

客户端默认 `pdfutil.license.legacy-enabled=true`，存量旧 AES 码仍可激活，
日志会提示换发。存量用户换发新码后，把开关设为 `false`
（或环境变量 `PDFUTIL_LICENSE_LEGACY_ENABLED=false`）并重新打包，
旧码（含伪造码）即全部失效。
