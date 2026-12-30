# 档通文件预检 · Windows x64 测试版

解压到可写的独立文件夹，双击 DocTrans-Scan-x64.exe。需要已有的 Microsoft Edge WebView2 Runtime。程序不会自动安装运行库、注册卸载项或修改系统环境变量。测试包未签名。请保留现有 DocTrans 安装版用于实际转换。

## 试用步骤

1. 选择文件、选择文件夹或拖入目录，查看分类、总大小与异常数量。目录递归扫描，跳过符号链接、空文件、不支持的格式和本批次重复路径。
2. JPEG 和 PNG 会显示尺寸，PDF 会检查前 1024 字节内的文件头。其他支持类型按扩展名分类。预检无法确认文件完整性、OCR 效果或归档合规性。
3. 添加多批任务可排队，最多保留 12 批，每页 100 项。暂停或取消在文件之间生效。移除记录不删除原文件。
4. 再次扫描同一目录可查看缓存命中数。缓存按路径、大小和修改时间复用，内容变更但这些信息未变时，请先清理缓存。退出后任务与内存缓存清空。
5. 三种转换模式仅保存偏好，本版本没有转换、授权或登录功能。主题和模式保存在 EXE 旁的 DocTrans-Go-Data/preferences.json，WebView2 数据也在该目录。退出后可删除独立试用文件夹。

## 从源码构建

构建机需要 Windows x64、Go 1.23 或更新版本、Node.js 22 和 npm。首次构建需要联网获取依赖，无需全局安装 Wails。仓库根目录执行以下 PowerShell 命令。

```powershell
.\desktop\build.ps1
```

脚本重新构建前端，清空 desktop/dist，运行 Go 单元测试，最后生成 desktop/out/DocTrans-Scan-x64.exe 并显示 SHA256。依赖锁文件变化后使用 -CleanInstall。不会调用 Electron 打包或 GitHub Actions。
