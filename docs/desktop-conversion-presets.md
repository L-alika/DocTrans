# 在下一批文件复用转换参数

例如每周发一批扫描图片，要求 JPG、质量 86、缩放 50%、灰度、150 DPI。第一次在“文档转换 → 处理方式 → 图片处理 → 调整参数”设好，展开“我的转换方案”，输入“邮件副本”，点**保存为新方案**。下次可先选本批文件，再选择“邮件副本”并点**套用方案**；界面会展开实际参数，仍由你确认处理、选择保存位置。用错文件类型、组件未就绪时，原有提示和限制照常生效。

可保存图片处理、扫描件 OCR、OFD、Office 导出、表格识别、质检的参数。三个转换模式仍负责推荐工具：选择方案不改全局模式、来源文件、文件顺序或输出目录，不创建监控规则，也不会自动把文件放入队列。没有可调参数的 PDF 操作仍直接使用，不需要建方案。

- 方案仅在本机，名称不可重复，最多 64 个。保存新名称不覆盖已有内容。替换和移除都有第二次确认，不影响原件、已排队任务及其输出。
- 方案存于桌面程序的数据目录 `conversion-presets.json`。另存时保留上次修改前的有效版本 `.bak`；首次保存也建立备份。若存储损坏，程序仍可正常手动转换。方案区可查看、套用有效备份；要恢复写入需主动确认。恢复时将不可读的旧内容另外保存为 `conversion-presets-unreadable-*.json`。无有效备份时可确认重建空列表。更新版本的格式不被旧程序覆盖。
- 方案仅保存显式命名和当前工具参数，不包含工作路径、业务文件、任务记录或授权配置。方案不是一串自动执行步骤。

## 开发回归（合成数据）

先构建真实前端生产资源，并在 `desktop` 模块构建只供测试使用的 Go 适配器。在项目根目录运行：

```sh
(cd frontend && npm run build)
(cd desktop && go test ./internal/core -run TestConversionPreset && go build -o /tmp/doctrans-preset-check ./internal/core/testdata/presetdriver)
DOCTRANS_PRESET_DRIVER=/tmp/doctrans-preset-check DOCTRANS_CHROMIUM=/path/to/chromium DOCTRANS_PLAYWRIGHT_MODULE=/path/to/playwright node frontend/tests/conversion-presets.browser.cjs frontend/dist
```

浏览器测试只访问本地临时 HTTP 服务的静态资源；系统文件选择框与窗口事件由夹具替代。Go 实际读写临时方案文件，通过真实任务队列处理新输入，并核对实际 JPG 尺寸与源文件哈希。整个过程不调用外部 OCR、授权服务、在线存储或真实业务资料。将脚本指向改动前构建并加 `--baseline` 可观察重启后自定义图片参数丢失的原问题。此验证不等于 Windows WebView2 或安装包验收。
