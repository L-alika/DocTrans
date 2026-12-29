// 仅在构建机下载。--check 不联网，完整离线版必须包含 Office 支持。
const fs = require('fs');
const path = require('path');
const https = require('https');
const { spawnSync } = require('child_process');

const APP_DIR = path.join(__dirname, '..');
const EMBEDDED_DIR = path.join(APP_DIR, 'embedded');
const DEPLOY_DIR = path.join(APP_DIR, 'deploy-package');
const JAR_PATH = path.join(APP_DIR, '..', 'doctrans-admin', 'target', 'doctrans-admin.jar');

// 与 stage-runtime.ps1 引用的文件名保持一致，改名必须两边同步。
const ARTIFACTS = [
  {
    file: '01_jdk-11.0.30.7-hotspot.zip',
    label: 'Temurin JDK 11.0.30+7 便携 zip（Eclipse Adoptium 官方 API）',
    url: 'https://api.adoptium.net/v3/binary/version/jdk-11.0.30%2B7/windows/x64/jdk/hotspot/normal/eclipse',
    magic: 'zip',
    minBytes: 50 * 1024 * 1024,
  },
  {
    file: '02_python-3.10.9-embed-amd64.zip',
    label: 'Python 3.10.9 嵌入版 zip（python.org 官方）',
    url: 'https://www.python.org/ftp/python/3.10.9/python-3.10.9-embed-amd64.zip',
    magic: 'zip',
    minBytes: 5 * 1024 * 1024,
  },
  {
    file: '04_Release-25.12.0-0.zip',
    label: 'Poppler 25.12.0 便携 zip（poppler-windows 官方发布）',
    url: 'https://github.com/oschwartz10612/poppler-windows/releases/download/v25.12.0-0/Release-25.12.0-0.zip',
    magic: 'zip',
    minBytes: 10 * 1024 * 1024,
  },
  {
    file: '05_LibreOffice_26.2.1_Win_x86-64.msi',
    label: 'LibreOffice 26.2.1 MSI（Document Foundation 官方）',
    // 26.2.1 已不是当前 stable 版，固定走官方 old 归档路径；升级版本时改此处与文件名。
    url: 'https://downloadarchive.documentfoundation.org/libreoffice/old/26.2.1.2/win/x86_64/LibreOffice_26.2.1.2_Win_x86-64.msi',
    magic: 'msi',
    minBytes: 100 * 1024 * 1024,
  },
];

const GS_INSTALLER = {
  file: '03_gs10060w64.exe',
  label: 'Ghostscript 10.06.0 官方安装器（Artifex，仅在构建机解压用）',
  url: 'https://github.com/ArtifexSoftware/ghostpdl-downloads/releases/download/gs10060/gs10060w64.exe',
  magic: 'exe',
  minBytes: 10 * 1024 * 1024,
};
const GS_PORTABLE_DIR = path.join(EMBEDDED_DIR, 'ghostscript-portable');
const GS_MARKER = path.join(GS_PORTABLE_DIR, 'bin', 'gswin64c.exe');

// deploy-package 中必须存在的关键 whl（文件名前缀，小写比较）。
const REQUIRED_WHEEL_PREFIXES = [
  'pymupdf-',
  'rapidocr_onnxruntime-',
  'pdf2image-',
  'numpy-',
  'onnxruntime-',
  'opencv_python-',
  'pillow-', 'shapely-', 'pyclipper-', 'pyyaml-', 'tqdm-',
];

function parseArgs(argv) {
  const opts = { check: false, force: false };
  for (const arg of argv) {
    if (arg === '--check') opts.check = true;
    else if (arg === '--force') opts.force = true;
    else if (arg === '--help' || arg === '-h') {
      console.log('用法: node scripts/fetch-embedded.js [--check] [--force]');
      process.exit(0);
    } else {
      console.error(`[错误] 未知参数: ${arg}（可用: --check --force）`);
      process.exit(2);
    }
  }
  return opts;
}

function fileOk(filePath, minBytes) {
  try {
    return fs.statSync(filePath).size >= (minBytes || 1);
  } catch (e) {
    return false;
  }
}

// 用文件头魔数挡住“下载到 HTML 错误页却当成安装包”的情况。
function magicOk(filePath, magic) {
  let head;
  try {
    const fd = fs.openSync(filePath, 'r');
    head = Buffer.alloc(8);
    fs.readSync(fd, head, 0, 8, 0);
    fs.closeSync(fd);
  } catch (e) {
    return false;
  }
  if (magic === 'zip') return head[0] === 0x50 && head[1] === 0x4b; // PK
  if (magic === 'exe') return head[0] === 0x4d && head[1] === 0x5a; // MZ
  if (magic === 'msi') {
    return head[0] === 0xd0 && head[1] === 0xcf && head[2] === 0x11 && head[3] === 0xe0;
  }
  return true;
}

function download(url, destPath, redirectsLeft) {
  return new Promise((resolve, reject) => {
    const req = https.get(url, { headers: { 'User-Agent': 'DocTrans-fetch-embedded' } }, (res) => {
      if ([301, 302, 303, 307, 308].includes(res.statusCode)) {
        res.resume();
        if (!res.headers.location || redirectsLeft <= 0) {
          reject(new Error(`重定向异常（HTTP ${res.statusCode}）: ${url}`));
          return;
        }
        download(new URL(res.headers.location, url).toString(), destPath, redirectsLeft - 1)
          .then(resolve, reject);
        return;
      }
      if (res.statusCode !== 200) {
        res.resume();
        reject(new Error(`HTTP ${res.statusCode}: ${url}`));
        return;
      }
      const tmpPath = destPath + '.part';
      const out = fs.createWriteStream(tmpPath);
      let settled = false;
      const fail = (err) => {
        if (settled) return;
        settled = true;
        out.destroy();
        try { fs.unlinkSync(tmpPath); } catch (e) { /* 忽略 */ }
        reject(err);
      };
      res.on('error', fail);
      res.on('aborted', () => fail(new Error(`下载中断: ${url}`)));
      out.on('error', fail);
      out.on('finish', () => {
        if (settled) return;
        settled = true;
        out.close(() => {
          try {
            fs.renameSync(tmpPath, destPath);
            resolve();
          } catch (e) {
            reject(e);
          }
        });
      });
      res.pipe(out);
    });
    req.setTimeout(120000, () => req.destroy(new Error(`下载超时: ${url}`)));
    req.on('error', reject);
  });
}

async function fetchArtifact(artifact, force) {
  const destPath = path.join(EMBEDDED_DIR, artifact.file);
  if (!force && fileOk(destPath, artifact.minBytes) && magicOk(destPath, artifact.magic)) {
    console.log(`[跳过] ${artifact.file} 已存在`);
    return;
  }
  console.log(`[下载] ${artifact.label}`);
  console.log(`       ${artifact.url}`);
  await download(artifact.url, destPath, 10);
  if (!fileOk(destPath, artifact.minBytes) || !magicOk(destPath, artifact.magic)) {
    try { fs.unlinkSync(destPath); } catch (e) { /* 忽略 */ }
    throw new Error(`${artifact.file} 下载后校验失败（大小或文件头不对），已删除，请重试或手动从官方源下载放入 embedded/`);
  }
  const mb = (fs.statSync(destPath).size / 1024 / 1024).toFixed(1);
  console.log(`[完成] ${artifact.file}（${mb} MB）`);
}

function find7z() {
  const candidates = [
    'C:\\Program Files\\7-Zip\\7z.exe',
    'C:\\Program Files (x86)\\7-Zip\\7z.exe',
    '7z',
    '7za',
  ];
  for (const candidate of candidates) {
    const probe = spawnSync(candidate, ['--help'], { encoding: 'utf8' });
    if (!probe.error && probe.status !== null) return candidate;
  }
  return null;
}

// 把 Ghostscript 官方 NSIS 安装器在构建机解压成便携目录树。
async function fetchGhostscriptPortable(force) {
  if (!force && fileOk(GS_MARKER, 1024)) {
    console.log('[跳过] ghostscript-portable/ 已存在（bin\\gswin64c.exe 就绪）');
    return;
  }
  const installerPath = path.join(EMBEDDED_DIR, GS_INSTALLER.file);
  if (force || !fileOk(installerPath, GS_INSTALLER.minBytes) || !magicOk(installerPath, 'exe')) {
    await fetchArtifact(GS_INSTALLER, force);
  }
  const sevenZip = find7z();
  if (!sevenZip) {
    throw new Error(
      '构建机未找到 7-Zip，无法把 Ghostscript 安装器解压为便携目录。\n' +
      '  Ghostscript 官方安装器禁用静默安装，不能在用户机上运行它。\n' +
      '  请二选一后重跑本脚本：\n' +
      '  1) 在构建机安装 7-Zip（https://www.7-zip.org/），或\n' +
      `  2) 手动用 7-Zip 把 embedded\\${GS_INSTALLER.file} 解压到 embedded\\ghostscript-portable\\，` +
      '确保存在 ghostscript-portable\\bin\\gswin64c.exe，并删除解压出的 $PLUGINSDIR 与 Uninstall.exe。'
    );
  }
  console.log(`[解压] 用 ${sevenZip} 解压 Ghostscript 为便携目录树...`);
  fs.rmSync(GS_PORTABLE_DIR, { recursive: true, force: true });
  fs.mkdirSync(GS_PORTABLE_DIR, { recursive: true });
  const result = spawnSync(
    sevenZip,
    ['x', installerPath, `-o${GS_PORTABLE_DIR}`, '-y'],
    { encoding: 'utf8' }
  );
  if (result.error || result.status !== 0 || !fileOk(GS_MARKER, 1024)) {
    throw new Error(
      `Ghostscript 解压失败（7-Zip 退出码 ${result.status}）。` +
      '请确认 embedded\\03_gs10060w64.exe 是官方完整安装器，或手动解压到 embedded\\ghostscript-portable\\。'
    );
  }
  // 清理 NSIS 安装器残留，只留运行时需要的目录（bin/lib/Resource/iccprofiles 等）。
  for (const junk of ['$PLUGINSDIR', 'Uninstall.exe', 'uninst.exe']) {
    fs.rmSync(path.join(GS_PORTABLE_DIR, junk), { recursive: true, force: true });
  }
  // 便携树就绪后删掉安装器 exe，避免打进安装包白占体积。
  try { fs.unlinkSync(installerPath); } catch (e) { /* 忽略 */ }
  console.log('[完成] ghostscript-portable/ 便携目录树就绪');
}

function checkWheels(problems) {
  let wheels = [];
  try {
    wheels = fs.readdirSync(DEPLOY_DIR).filter((name) => name.toLowerCase().endsWith('.whl'));
  } catch (e) {
    problems.push(`deploy-package/ 目录不存在（${DEPLOY_DIR}），Python 离线 whl 缺失`);
    return;
  }
  if (wheels.length === 0) {
    problems.push('deploy-package/ 中没有任何 .whl，Python 依赖无法离线安装');
    return;
  }
  for (const name of wheels) {
    if (!magicOk(path.join(DEPLOY_DIR, name), 'zip')) problems.push('无效 wheel 或 Git LFS 指针: ' + name);
  }
  const lower = wheels.map((name) => name.toLowerCase());
  for (const prefix of REQUIRED_WHEEL_PREFIXES) {
    if (!lower.some((name) => name.startsWith(prefix))) {
      problems.push(`deploy-package/ 缺少关键 Python 包: ${prefix}*.whl`);
    }
  }
  console.log(`[检查] deploy-package/ 共 ${wheels.length} 个 whl`);
}

// 返回 { problems }；problems 非空即构建必须失败（防残包）。
function collectProblems() {
  const problems = [];
  for (const artifact of ARTIFACTS) {
    const destPath = path.join(EMBEDDED_DIR, artifact.file);
    const ok = fileOk(destPath, artifact.minBytes) && magicOk(destPath, artifact.magic);
    if (ok) {
      console.log(`[OK] embedded/${artifact.file}`);
    } else {
      problems.push(`缺少必需离线包: embedded/${artifact.file}（${artifact.label}）`);
    }
  }
  if (fileOk(GS_MARKER, 1024)) {
    console.log('[OK] embedded/ghostscript-portable/bin/gswin64c.exe');
  } else {
    problems.push('缺少必需离线包: embedded/ghostscript-portable/bin/gswin64c.exe（Ghostscript 便携目录树）');
  }
  checkWheels(problems);
  const models = path.join(APP_DIR, '..', 'models', 'rapidocr');
  for (const name of ['ch_PP-OCRv6_medium_det_infer.onnx', 'ch_PP-OCRv6_medium_rec_infer.onnx',
    'ch_ppocr_mobile_v2.0_cls_infer.onnx', 'ppocr_keys_v6.txt']) {
    if (!fileOk(path.join(models, name), 1024)) problems.push('OCR 模型或字典缺失: ' + name);
  }
  for (const name of ['Inter-Regular.ttf', 'Inter-Bold.ttf', 'Inter-Medium.ttf', 'Inter-SemiBold.ttf', 'MaterialSymbolsOutlined.ttf']) {
    if (!fileOk(path.join(APP_DIR, 'src', 'assets', 'fonts', name), 1024)) problems.push('字体缺失: ' + name);
  }
  if (fileOk(JAR_PATH, 1024)) {
    console.log('[OK] doctrans-admin/target/doctrans-admin.jar');
  } else {
    problems.push('缺少后端 JAR: doctrans-admin/target/doctrans-admin.jar（请先在仓库根目录执行 mvn package）');
  }
  return { problems };
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  fs.mkdirSync(EMBEDDED_DIR, { recursive: true });

  if (!opts.check) {
    for (const artifact of ARTIFACTS) {
      await fetchArtifact(artifact, opts.force);
    }
    await fetchGhostscriptPortable(opts.force);
  }

  const { problems } = collectProblems();
  if (problems.length > 0) {
    console.error('\n[失败] 离线依赖不完整，拒绝继续构建（避免打出残包）：');
    for (const problem of problems) console.error(`  - ${problem}`);
    console.error('构建机请先执行 git lfs pull、构建后端，再在 electron-app 运行 npm run fetch-embedded。');
    process.exit(1);
  }
  console.log(opts.check ? '[通过] 离线依赖完整，可以构建。' : '[通过] 离线依赖已备齐，可以构建。');
}

main().catch((err) => {
  console.error(`[失败] ${err.message}`);
  process.exit(1);
});
