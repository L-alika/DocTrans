# OCR 本地进程文字传输完整性

Go 桌面端与便携 Python OCR 服务通过逐行 JSON 交换请求与结果。协议固定为
UTF-8，不应跟随 Windows 当前代码页；否则中文可能被替换为 U+FFFD，中文目录
还可能被错误解码，造成路径找不到。

自第 12 阶段追加修复起：

- 仅启动的 OCR Python 子进程使用 `-X utf8`、`PYTHONUTF8=1`、
  `PYTHONIOENCODING=utf-8:strict`；不修改 Windows 环境变量、全局 Python
  配置或其他程序。
- 读取响应时校验原始 UTF-8、JSON 解析和成功响应编号。若识别文字含 Unicode
  替换字符（包括不成对的 JSON 代理转义被解码出的替换字符），该文件明确失败，
  不生成损坏的可搜索 PDF/OFD 文字层，也不改原件。其它正常文件仍遵循原有批处理
  失败隔离规则。
- 正常中文、英文、有效 Unicode 转义与页面顺序保持不变。该检查防止传输乱码，
  不能保证 OCR 本身逐字无误；不替代对档案的人工校对。

回归测试在 Windows 使用合成双语扫描、已有便携 Python/PP-OCRv6 及独立
ZIP/XML/PDF 读回。不表示已完成干净机器离线安装或所有阅读器的兼容认证。

