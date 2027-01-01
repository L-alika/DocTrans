# 查看 PDF / OFD 已有文字层

在「文档转换」单独选一份 PDF 或 OFD，处理方式选「查看文字层」（也可在查找工具中搜索“文字核对”“PDF转TXT”）。点击「查看已有文字」。按文档实际页序浏览、跳页；可以选中或复制当前页文字，或另存当前页/全部物理页的 UTF-8 TXT。整个过程读取已有文字，不运行 OCR，不修正字词，不创建任务或搜索索引，不改变原件、签名或已有产物。

**重要：**文字层可能含透明、隐藏、被遮盖的文字，例如双层扫描件中的 OCR 文字、黑框覆盖但未真正删除的内容。复制、导出和分享前需核实敏感信息。提取结果不保证阅读顺序、字符映射或识别质量正确；也不是完整批注、表单字段、签名外观或视觉脱敏的校验工具。

- 有文字：展示提取结果。结构空白：未发现页面绘制对象（不表示图像清晰度或视觉空白判断）。无文字：可能是扫描图片、矢量图形或只有批注的页。不可完整提取：内容结构/压缩流/字符映射等无法核实，明确保留原物理页号；不能把错误当成空白。
- TXT 是 UTF-8 文本（换行 LF），每个物理页有明确页号与状态，页间用换页符分隔。文本内其它非打印控制字符显示为形如 \u000C 的转义形式，避免与页边界混淆。OFD 同页的文字对象按存储顺序合并为行，不复现原版式。没有文字或结构空白的页仍占原来的页位置。整份导出遇任何不可核实页即停止，不发布部分 TXT；可对其它可读页单独另存。
- 仅支持未加密、可核实页目录的普通 PDF / 单文档 OFD。OFD 加密或声明权限限制、模板/复杂批注/复合绘制结构等报告不支持。签名相关结构可只读提示，不验证签名有效性，TXT 不是签名副本。已加密文件不尝试密码，不解除保护。
- 当前上限为源文件 128 MiB、1000 页、单页约 20 万字符、一次 TXT 16 MiB；OFD 页面 XML 总量不超过 128 MiB。超限时明确停止，不截断伪装成功。逐页读取仅向界面返回当前页文字；不解码图像资源作视觉检查。
- 保存位置由用户明确选择，使用新建 DocTrans-随机目录内的 text-layer.txt 或 page-物理页号.txt。已有文件均不覆盖。取消选择目录或在发布前取消导出不生成副本；预览后文件字节发生变化时，重新选择源文件。

## 复核

从项目根目录（依赖与工具已存在）运行：

```sh
(cd desktop && go test ./internal/core -run TestTextReview && go build -o /tmp/doctrans-textreview ./internal/core/testdata/textreviewdriver)
python3 desktop/internal/core/testdata/text_review_fixture.py e2e /tmp/doctrans-textreview
(cd frontend && npm run build)
DOCTRANS_TEXT_REVIEW_DRIVER=/tmp/doctrans-textreview DOCTRANS_PLAYWRIGHT_MODULE=/path/to/playwright DOCTRANS_CHROMIUM=/path/to/chromium node frontend/tests/text-review.browser.cjs frontend/dist
```

独立 PyMuPDF 生成普通 PDF，OFD ZIP/XML 生成普通双层结构；Poppler 与独立 XML 读取对照 UTF-8 TXT 的中日英文字、隐藏/遮盖文字、物理页界及结构空白/无文字。实际 Go 处理与 Vue 工作台联动。系统文件框、剪贴板和窗口事件在浏览器回归中用合成夹具代替；真机 WebView2 和安装包另验。
