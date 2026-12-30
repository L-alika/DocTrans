# 授权签发工具（Go 版，离线）

与旧版 `tools/license-generator`（Java）产出**同一格式**的 V2 ECDSA 授权码：
绑定 MAC 的码在新旧两版客户端都能校验；绑定机器码（`DT-XXXX-…`）或带功能
范围的码只有 Go 版认识。旧版 AES 码已停用，不再签发。

## 用法

需要 Go 1.23+。在**发码机**（不是用户机器、不是 CI）上运行：

```bash
cd tools/license-issuer
go run . keygen                          # 仅首次：生成密钥对
go run . DT-XXXX-XXXX-XXXX-XXXX 365      # 按机器码发码（推荐，用户不暴露 MAC）
go run . AA-BB-CC-DD-EE-FF 0             # 按 MAC 发码（兼容旧版客户端），0=永久
go run . DT-XXXX-XXXX-XXXX-XXXX 365 -features convert,ocr   # 限定功能范围
```

也可以先 `go build -o license-issuer .` 再用二进制。功能名：
`convert`（图片/PDF 基础转换）、`ocr`、`ofd`、`office`、`archive`（档案著录）、
`tasks`（任务中心/监控/检索）。不写 `-features` = 全部功能。

## 密钥保管（最重要）

- `license-private.txt` 是私钥：**离线保管**（加密 U 盘等），绝不提交仓库
  （`.gitignore` 已排除 `license-private*.txt`）、绝不发给用户、绝不放进
  安装包/便携包/聊天记录。
- 工具拒绝覆盖已有密钥文件，防止误操作使已发授权码全部失效。
- 私钥丢失 = 无法再发与现有公钥匹配的码，只能换密钥对并给所有用户换码。
- 私钥泄露 = 任何人可伪造授权码，须立即轮换：备份移走旧私钥 → `keygen`
  新密钥对 → 新公钥随新版客户端发布 → 给全部用户换码。
- 已有旧版密钥对（`tools/license-generator/license-private.txt`）可直接
  复制到本目录继续用，存量授权码无需换发；**不要**为 Go 版另生成一对，
  否则新旧码互不兼容。

## 公钥配置

`license-public.txt` 的内容填入客户端二选一，配置后重新打包：

1. 源码：`desktop/internal/core/license.go` 的 `LicensePublicKeyB64`
   （占位符 `REPLACE_WITH_FORMAL_LICENSE_PUBLIC_KEY` 处）。
2. 构建注入（不改源码）：
   `go build -ldflags "-X doctrans/desktop/internal/core.LicensePublicKeyB64=<公钥>"`，
   或 `desktop/build.ps1` 时设置环境变量 `DOCTRANS_LICENSE_PUBLIC_KEY`。

未配置正式公钥的构建不限制任何功能（试用/测试构建不会锁死），授权页会
明确提示。用户激活流程与排查见 `docs/license-guide.md`。
