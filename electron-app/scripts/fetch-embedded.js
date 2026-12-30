// 仅在构建机下载。--check 不联网，完整离线版必须包含 Office 支持。
const fs = require('fs');
const path = require('path');
const { createHash } = require('node:crypto');
const { setTimeout: delay } = require('node:timers/promises');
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
    direct: 'https://github.com/adoptium/temurin11-binaries/releases/download/jdk-11.0.30%2B7/OpenJDK11U-jdk_x64_windows_hotspot_11.0.30_7.zip',
    sha256: '925a63cb019fd605579e639980e99abefb3186e79f36979183dc45b294d6bf0f',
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
    // 保持缓存槽文件名兼容旧版 stage-runtime.ps1，实际版本由 SHA-256 判定。
    label: 'LibreOffice 26.2.7 MSI',
    url: 'https://download.documentfoundation.org/libreoffice/stable/26.2.7/win/x86_64/LibreOffice_26.2.7_Win_x86-64.msi',
    mirrors: [
      'https://mirrors.ustc.edu.cn/tdf/libreoffice/stable/26.2.7/win/x86_64/LibreOffice_26.2.7_Win_x86-64.msi',
      'https://ftp.fau.de/tdf/libreoffice/stable/26.2.7/win/x86_64/LibreOffice_26.2.7_Win_x86-64.msi',
    ],
    sha256: '480fecf759fc6393bd614fbf43753eb95a8198fc1a065d41b727e3b664cd1e59',
    legacySha256: '045e03473c5cc2f07bce9fe7709394d84236e744fe08c58407dd18d8eb002e10',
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

function valid(file, artifact, cached = true) {
  if (!fileOk(file, artifact.minBytes) || !magicOk(file, artifact.magic)) return false;
  if (!artifact.sha256) return true;
  const digest = sha256(file);
  return digest === artifact.sha256 || (cached && digest === artifact.legacySha256);
}

async function fetchArtifact(artifact, force, run = spawnSync, wait = delay, dir = EMBEDDED_DIR) {
  const dest = path.join(dir, artifact.file);
  const part = dest + (artifact.legacySha256 ? '.' + artifact.sha256.slice(0, 12) : '') + '.part';
  if (!force && valid(dest, artifact)) {
    console.log('[跳过] ' + artifact.file + ' 已存在');
    return;
  }
  const urls = [artifact.direct, artifact.url, ...(artifact.mirrors || [])].filter(Boolean);
  if (force) fs.rmSync(part, {force: true});
  for (let attempt = 0; attempt < 5; attempt++) {
    const url = urls[attempt % urls.length];
    console.log('[下载 ' + (attempt + 1) + '/5] ' + artifact.label + ' ' + new URL(url).hostname);
    // 仅对固定了哈希的文件续传，防止拼接不同版本。
    const resume = artifact.sha256 && fileOk(part);
    const result = run(process.platform === 'win32' ? 'curl.exe' : 'curl', [
      '-q', '-fL', '--proto', '=https', '--progress-bar', '--connect-timeout', '25',
      '--speed-limit', '1024', '--speed-time', '60',
      ...(resume ? ['-C', '-'] : []), '-o', part, url
    ], {stdio: 'inherit'});
    if (result.error) throw result.error;
    if (result.status === 0 && valid(part, artifact, false)) {
      fs.renameSync(part, dest);
      console.log('[完成] ' + artifact.file);
      return;
    }
    const reason = result.status === 0 ? '文件校验失败' : 'curl ' + result.status;
    if (!artifact.sha256 || [0, 33, 36].includes(result.status)) fs.rmSync(part, {force: true});
    if (attempt === 4) throw new Error(artifact.file + ' 下载失败，' + reason + '。可重新运行 npm run fetch-embedded');
    console.warn(reason + '，稍后自动重试');
    await wait(2000 * (attempt + 1));
  }
}

const SEVEN_ZIP = {
  file: '7z2606-x64.msi',
  label: '7-Zip 26.06 构建工具（仅提取，不安装）',
  url: 'https://github.com/ip7z/7zip/releases/download/26.06/7z2606-x64.msi',
  mirrors: ['https://www.7-zip.org/a/7z2606-x64.msi'],
  sha256: '6dc822569e777d9a3ecd5ffcbc22b55600af87e6c5d9810a64e8566cf5a4af9f',
  magic: 'msi',
  minBytes: 2003456,
};

async function ensure7z(dir = EMBEDDED_DIR, run = spawnSync, fetch = fetchArtifact) {
  const cache = path.join(dir, 'tools', '7zip-26.06');
  const local = path.join(cache, '7z.exe');
  function supportsNsis(exe) {
    const result = run(exe, ['i'], {encoding: 'utf8'});
    return result.status === 0 && /\bNSIS\b/i.test(result.stdout);
  }
  if (fs.existsSync(local) && supportsNsis(local)) return local;
  for (const exe of ['C:\\Program Files\\7-Zip\\7z.exe', 'C:\\Program Files (x86)\\7-Zip\\7z.exe', '7z', '7za']) {
    if (supportsNsis(exe)) return exe;
  }
  await fetch(SEVEN_ZIP, false, run, delay, dir);
  const temp = fs.mkdtempSync(path.join(dir, 'extract-7zip-'));
  try {
    // Administrative image only. Never register the MSI on this machine.
    const result = run('msiexec.exe', ['/a', path.join(dir, SEVEN_ZIP.file), 'TARGETDIR=' + temp, '/qn', '/norestart']);
    if (result.error) throw result.error;
    if (result.status !== 0) throw new Error('7-Zip 便携提取失败，msiexec 错误码 ' + result.status);
    const binary = fs.readdirSync(temp, {recursive:true}).find(name => path.basename(name).toLowerCase() === '7z.exe');
    if (!binary) throw new Error('7-Zip 工具包中未找到 7z.exe');
    fs.mkdirSync(cache, {recursive:true});
    for (const name of ['7z.dll', '7z.exe']) {
      fs.copyFileSync(path.join(temp, path.dirname(binary), name), path.join(cache, name));
    }
    if (!supportsNsis(local)) throw new Error('缓存的 7-Zip 无法读取 NSIS 文件');
    return local;
  } finally {
    fs.rmSync(temp, {recursive:true, force:true});
  }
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
  const sevenZip = await ensure7z();
  console.log(`[解压] 用 ${sevenZip} 解压 Ghostscript 为便携目录树...`);
  fs.rmSync(GS_PORTABLE_DIR, { recursive: true, force: true });
  fs.mkdirSync(GS_PORTABLE_DIR, { recursive: true });
  const result = spawnSync(
    sevenZip,
    ['x', installerPath, `-o${GS_PORTABLE_DIR}`, '-y'],
    { encoding: 'utf8' }
  );
  if (result.error || result.status !== 0 || !fileOk(GS_MARKER, 1024)) {
    fs.rmSync(GS_PORTABLE_DIR, {recursive:true, force:true});
    throw new Error(
      `Ghostscript 解压失败（7-Zip 退出码 ${result.status}）。` +
      '请确认 embedded\\03_gs10060w64.exe 是官方完整安装器，或手动解压到 embedded\\ghostscript-portable\\。'
    );
  }
  // 清理 NSIS 安装器残留，只留运行时需要的目录（bin/lib/Resource/iccprofiles 等）。
  for (const junk of ['$PLUGINSDIR', 'Uninstall.exe', 'uninst.exe']) {
    fs.rmSync(path.join(GS_PORTABLE_DIR, junk), { recursive: true, force: true });
  }
  console.log('[完成] ghostscript-portable/ 便携目录树就绪');
}

const MODEL_FILES = ['ch_PP-OCRv6_medium_det_infer.onnx', 'ch_PP-OCRv6_medium_rec_infer.onnx',
  'ch_ppocr_mobile_v2.0_cls_infer.onnx', 'ppocr_keys_v6.txt'];
const FONT_FILES = ['Inter-Regular.ttf', 'Inter-Bold.ttf', 'Inter-Medium.ttf', 'Inter-SemiBold.ttf', 'MaterialSymbolsOutlined.ttf'];

function sha256(file) {
  const hash = createHash('sha256');
  const buffer = Buffer.allocUnsafe(1024 * 1024);
  const fd = fs.openSync(file, 'r');
  try {
    let n;
    while ((n = fs.readSync(fd, buffer, 0, buffer.length, null)) > 0) hash.update(buffer.subarray(0, n));
  } finally {
    fs.closeSync(fd);
  }
  return hash.digest('hex');
}

// Read committed blobs even when the working index is missing entries. Never reset the index.
function restoreAssets(root = path.resolve(APP_DIR, '..')) {
  function git(...args) {
    const r = spawnSync('git', args, {cwd:root, encoding:'utf8'});
    if (r.status !== 0) throw new Error(r.error?.message || r.stderr);
    return r.stdout;
  }
  if (!fs.existsSync(path.join(root, '.git'))) return;
  const ref = git('rev-parse', 'HEAD').trim();
  const wheels = git('ls-tree', '-r', '--name-only', ref, '--', 'electron-app/deploy-package')
    .split(/\r?\n/).filter(f => f.endsWith('.whl'));
  const pending = [];
  for (const name of [...wheels, ...MODEL_FILES.map(n => 'models/rapidocr/' + n),
    ...FONT_FILES.map(n => 'electron-app/src/assets/fonts/' + n)]) {
    const dest = path.join(root, name);
    if (fs.existsSync(dest) && fs.statSync(dest).size > 0) {
      if (fs.statSync(dest).size > 1024 || !fs.readFileSync(dest,'utf8').startsWith('version https://git-lfs.github.com/spec/v1')) continue;
    }
    const blob = git('show', ref + ':' + name);
    const match = blob.match(/^version https:\/\/git-lfs.github.com\/spec\/v1\noid sha256:([a-f0-9]{64})\nsize (\d+)\n?$/);
    if (!match && !name.endsWith('.txt')) throw new Error('无法识别 Git LFS 记录 ' + name);
    pending.push({name, dest, blob, match});
  }
  if (!pending.length) return;
  const files = pending.filter(item => item.match).map(item => item.name);
  if (files.length) {
    console.log('[恢复] 从 Git LFS 缓存或远端提取 ' + files.length + ' 个文件');
    const result = spawnSync('git', ['lfs','fetch','--include=' + files.join(','),'--exclude=', 'origin', ref],
      {cwd:root, stdio:'inherit'});
    if (result.status !== 0) console.warn('批量获取未完成，将逐个从缓存或 Git LFS 恢复');
  }
  for (const {name,dest,blob,match} of pending) {
    fs.mkdirSync(path.dirname(dest), {recursive:true});
    const temp = dest + '.' + process.pid + '.tmp';
    try {
      if (match) {
        const fd = fs.openSync(temp,'wx');
        try {
          const result = spawnSync('git', ['lfs','smudge','--',name], {
            cwd:root, input:blob, stdio:['pipe',fd,'inherit'],
            env:{...process.env, GIT_LFS_SKIP_SMUDGE:'0'}
          });
          if (result.status !== 0) throw new Error('Git LFS 无法恢复 ' + name);
        } finally { fs.closeSync(fd); }
        if (fs.statSync(temp).size !== Number(match[2]) || sha256(temp) !== match[1]) {
          throw new Error('Git LFS 文件大小或 SHA-256 不匹配 ' + name);
        }
      } else fs.writeFileSync(temp,blob,{flag:'wx'});
      fs.renameSync(temp,dest);
    } finally { fs.rmSync(temp,{force:true}); }
  }
  console.log('[完成] 已恢复 ' + pending.length + ' 个构建资源');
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
    const ok = valid(destPath, artifact);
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
  for (const name of MODEL_FILES) {
    if (!fileOk(path.join(models, name), 1024)) problems.push('OCR 模型或字典缺失: ' + name);
  }
  for (const name of FONT_FILES) {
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
    restoreAssets();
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

module.exports = {fetchArtifact, ensure7z, restoreAssets};
if (require.main === module) main().catch((err) => {
  console.error(`[失败] ${err.message}`);
  process.exit(1);
});
