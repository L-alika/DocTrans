# 添加 PDF 页码

适合整理扫描件、合同附件和普通报告。打开「文档转换」，单独选择一份 PDF，处理方式选「添加 PDF 页码」，点「设置页码」。支持 128 MB、2000 页以内普通 PDF。

- 范围按 PDF **实际页序号**选择。例如第 3 到第 12 页，起始编号为 1，则前两页不加编号，第 3 页标 1，第 12 页标 10。
- 选择左侧、居中或右侧页脚，字号 8–18 磅。页脚边距约 8.5 毫米；选择不同页面预览，包括横向或旋转过的页面。请确认页码不遮挡原有页脚内容：本工具不识别或移除旧页码，也不重新排版文档。
- 点击「另存新 PDF」，选择保存目录。生成独立的 DocTrans-随机编号/numbered.pdf，原件及已有输出均保留。取消保存不生成副本；预览后原件发生变化时，重新选择文档再处理。
- 页码以普通 PDF 文字对象写入，不转为图片。原有页面边界、旋转、内容流、普通链接及书签保留。
- 档案扫描件应在添加页码前先质检原件。新增页脚会改变可见墨迹，不能拿编号后的文件判断未编号原件是否曾是空白页。
- 无法核实页面内容流、交叉引用表或加密状态时拒绝另存（包括损坏或不受支持的编码）。暂不支持已加密（包括权限密码）、含签名域、复杂表单/批注、附件、交互动作、图层、声明 PDF/A、PDF/X 或 PDF/UA 的文件。不尝试密码或移除文档保护，也不承诺保持未识别的专有合规格式。

## 独立开发验收

项目根目录先构建实际 UI，再构建仅用于离线合成资料的 Go 测试适配器。

```sh
(cd frontend && npm run build)
(cd desktop && go test ./internal/core -run TestPageNumbers && go build -o /tmp/doctrans-numberdriver ./internal/core/testdata/numberdriver)
python3 desktop/internal/core/testdata/page_number_fixture.py e2e /tmp/doctrans-numberdriver
DOCTRANS_NUMBER_DRIVER=/tmp/doctrans-numberdriver DOCTRANS_PLAYWRIGHT_MODULE=/path/to/playwright DOCTRANS_CHROMIUM=/path/to/chromium node frontend/tests/page-numbers.browser.cjs frontend/dist
```

Python 验收需已有 PyMuPDF 和 Poppler；合成五页文档含混合页幅、非零裁剪边界、90/180/270 度旋转、文字、图像、链接/书签、最后一页原为空白。独立比较真实 Go 输出的物理几何、字体位置、原内容流、原像素和源文件 SHA256。Chromium 连接 Go 的真实检查/输出 API，操作 PDF.js 实际预览；系统文件框和 Wails 事件以夹具替代。Windows 安装及真实原生文件框另做验证。
