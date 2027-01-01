# PDF 整页渲染：构建与发行核对

本地 Go 桌面版将 `github.com/klippa-app/go-pdfium v1.15.0` 自带的 PDFium WebAssembly 通过 `github.com/tetratelabs/wazero v1.9.0` 嵌入程序。运行时不下载二进制、不安装系统阅读器，不给 WASM 模块宿主文件系统访问。Go 模块由 `desktop/go.mod`、`go.sum` 锁定。

- go-pdfium 封装层的原始许可证见 `go-pdfium-MIT.txt`。
- wazero 运行时的原始许可证见 `wazero-Apache-2.0.txt`。
- 此版本模块内 `webassembly/pdfium.wasm` 的 SHA-256：`8238cc928fcf638751f409cce2417ba33a265e8462e9502bb9d29ef4a01c5eaf`。
- **发布前仍需完成**：将确切预编译 PDFium 版本、PDFium 自身及其所含第三方组件的版权和许可通知核对后随正式/绿色版提供。不能用上面两个 Go 包的许可证代替 PDFium 第三方清单。还需中文原生字体、复杂图形、旋转和独立阅读器金样验收。
- 这里的“自包含”只指 PDF 整页渲染，不代表 PP-OCR、Office 或 WebView2 已完成离线打包。

此目录不是正式发布许可清单；阶段 14 的完整发行验收未通过前，不发布发行包。
