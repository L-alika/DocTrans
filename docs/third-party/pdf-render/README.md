# PDFium 7309 的离线发行核对

**当前阻塞发行。** [7309-sources.json](7309-sources.json) 记录 69 份上游原文、头部或构建资料的固定地址和 SHA-256。文件与来源匹配只能说明原文字节一致。没有取得能和这个 WASM 绑定的链接清单、构建参数和完整授权复核记录。不可据此宣称第三方声明齐全，也不可拿其他平台或同版本原生包的声明代替。

## 可以复核的身份

- [go-pdfium v1.15.0](https://github.com/klippa-app/go-pdfium/tree/d83a328ef364a9a2ad01ffc0eeea4fa3ef45ca04) 和 [PR #240](https://github.com/klippa-app/go-pdfium/pull/240) 中的 [WASM 更新提交](https://github.com/klippa-app/go-pdfium/commit/8b19aa6594776d77ea4867fdd7e40835fe6bcbff)，两棵 Git 树的 `webassembly/pdfium.wasm` 均为 `4bd518b6964540000483ec39cc5b3ec348aa8c13`。PR 说明 PDFium 7309 与 Emscripten 4.0.11。基线记录的 SHA-256 是 `8238cc928fcf638751f409cce2417ba33a265e8462e9502bb9d29ef4a01c5eaf`。本轮仅核实 Git 树条目，未获取二进制。打包时同时核对已批准缓存的两种标识。
- [PDFium chromium/7309](https://pdfium.googlesource.com/pdfium/+/refs/heads/chromium/7309/) 对应 `0db284a42a94da8579c1491ee9756ea66dfbf75c`，树 `249a0733279b8615d9fba8032b3c9958eac8f1d3`。[LICENSE](https://pdfium.googlesource.com/pdfium/+/0db284a42a94da8579c1491ee9756ea66dfbf75c/LICENSE) 包含 PDFium Authors 的 BSD 条款和 Apache 2.0 正文，原样保留，不截成单一条款。[DEPS](https://pdfium.googlesource.com/pdfium/+/0db284a42a94da8579c1491ee9756ea66dfbf75c/DEPS) 固定外部源码，[third_party/BUILD.gn](https://pdfium.googlesource.com/pdfium/+/0db284a42a94da8579c1491ee9756ea66dfbf75c/third_party/BUILD.gn) 说明可选编译目标。分支快照与此预编译产物的精确关系仍须证明。
- 封装层 [go-pdfium MIT](https://github.com/klippa-app/go-pdfium/blob/d83a328ef364a9a2ad01ffc0eeea4fa3ef45ca04/LICENSE) 和 [wazero v1.9.0 Apache 2.0](https://github.com/tetratelabs/wazero/blob/96f2052f6d12cccc29193f5452c635b76d8a036d/LICENSE) 与本目录两份许可原文匹配。同时 [wazero v1.9.0 原始 NOTICE](https://raw.githubusercontent.com/tetratelabs/wazero/96f2052f6d12cccc29193f5452c635b76d8a036d/NOTICE) 单独随包提供（原始42字节，SHA-256 `e6f0c5c151a3ff1eba8f5930a31ec084ca6d7adda43c8675ab81f7d36af50b4f`），保留署名原文。Apache 2.0 第4条的相关归属不能由通用许可正文代替。三个文件均取锁定版本原始字节并固定 SHA-256，禁止清单用不同内容的指纹替代；Windows Git 检出时保持原始字节。它们均不抵扣引擎声明或证明其余组件已合规。

## 归属和差异

每个 ID 可在索引中定位到上游路径。`engine` 是引擎原文，`candidate` 是保守收集范围，`conditional` 要求逐项纳入或以实际构建记录说明排除理由，`evidence` 仅供核对。分类反映发行审查策略，不断言构建时已链接或已获再分发许可。

| 核对范围 | 归属和要点 |
|---|---|
| agg23、bigint、lcms、libopenjpeg、libtiff | PDFium 树内副本。分别核对 Maxim Shemanarev、Matt McCutchen、Marti Maria Saguer、UCL 等多位署名者、Sam Leffler 和 Silicon Graphics。保留各自原文与指定源码头。Big Integer 的原文含作者公有领域声明。 |
| abseil、fast_float、fp16、freetype、llvm-libc | 由 DEPS 和同树 README 决定源码来源。Abseil 的 Apache 条款、fast_float 的 MIT 选项、FreeType 项目 FTL 与 LLVM 例外条款分别处理。FP16 树内元数据所述修订与 DEPS 不同，保留两个来源。核对 FTL 要求的致谢、适用年份和实际编入的代码。 |
| libjpeg_turbo、ijg、zlib | 保留 libjpeg-turbo 的 LICENSE.md 和 README.ijg，另核实 IJG 要求的成品致谢和 SIMD 来源。zlib 在该修订的 LICENSE 仍标 1.2.12，zlib.h 与 README.chromium 标 1.3.1，分别记录，不能只用旧 LICENSE。 |
| Emscripten、musl、libc++、libc++abi、compiler-rt | 核对 [4.0.11 源码](https://github.com/emscripten-core/emscripten/tree/d3432e7a2a6585331c94b041973fb16c9f332ce4) 中工具、C 库和 LLVM 运行库各自声明。另列 Chromium DEPS 中 libc++ 与 ABI 的不同修订。待核实最终链接器输入、补丁、WASI 和其他实际系统库。 |
| 可选和测试目标 | 分开审查 V8、Strongtalk、fdlibm、inspector protocol、ICU、dragonbox、Highway、simdutf、Skia、XFA 相关 PNG/TIFF、libunwind、cpu_features、Catapult、NotoSansCJK、pymock。GoogleTest 等测试工具、PartitionAlloc、额外字体与 CMap、其他内嵌资源需据构建材料确认。新增项先补齐证据和索引。 |

[同日的构建配方](https://github.com/jerbob92/pdfium-binaries/tree/f0ad51f7700062dc75654e3173f2ba7f8d1d9e8f/steps) 提供核对线索。其 [08-licenses.sh](https://github.com/jerbob92/pdfium-binaries/blob/f0ad51f7700062dc75654e3173f2ba7f8d1d9e8f/steps/08-licenses.sh) 从 build.ninja 提取库名，部分按源码头抽取，未识别项只警告。不能据默认 V8/XFA 开关或脚本分支直接推导实际清单。仍需原始构建的 args.gn、build.ninja、链接 map 或等价的可验证 SBOM、修补记录、随附 licenses，以及与此 WASM 的可验证绑定。应检查脚本遗漏、致谢措辞、下游修改和依赖各自的分发义务。不能以没有找到某条 notice 作为排除证据。

## 离线核对原文

只读工具 `node desktop/installer/audit-sources.cjs <原文目录>` 读取每个记录 ID 对应的 `<id>.txt`。Gitiles 使用 `?format=TEXT` 的 Base64 解码原文，GitHub 使用固定提交的 raw 文件，均保留字节和换行。带 `firstLines` 的项先核对完整源文件 `sourceSHA256`，再核对前 N 行（含 LF）对应的 notice 指纹 `sha256`。其余项直接核对 `sha256`。审计目录与发行目录分开，打包时只提供经过审查的 notice 文本。工具不下载、不执行、不自动批准任何材料。发行输入见[打包说明](../../../desktop/installer/README.md)。
