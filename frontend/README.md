# 档通桌面设计预览

在 frontend 目录运行 `npm ci` 和 `npm run dev`。生产构建使用 `npm run build`。此目录与 electron-app 独立，暂不替换现有安装程序。

选择处理模式后添加文件，也可拖放或粘贴。文件夹使用系统选择器。清单仅在内存中保存，刷新后清空。按相对路径或文件名、大小、修改时间去重，不读取文件内容进行比对。

核对页为本阶段终点。下一阶段通过 src/workspace.ts 中的 ConversionEngine 接口连接后端，桌面文件路径和授权令牌由适配器处理。

Windows Go 桌面端共用此构建入口，通过 Wails 接口加载 Desktop.vue。浏览器继续使用原有预览。详见 [桌面构建说明](../desktop/README.md)。
