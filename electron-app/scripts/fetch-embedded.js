#!/usr/bin/env node
/*
 * 档通 DocTrans 离线依赖下载 / 完整性检查
 *
 * 用法（在 electron-app 目录）：
 *   node scripts/fetch-embedded.js                 下载缺失依赖到 embedded/（已存在跳过）
 *   node scripts/fetch-embedded.js --check         只检查，不下载；缺必需包时非零退出
 *   node scripts/fetch-embedded.js --no-libreoffice 跳过可选的 LibreOffice 组件
 *   node scripts/fetch-embedded.js --force         强制重新下载（覆盖已有文件）
 *
 * 设计说明：
 * - 全部依赖从官方源下载，文件名与 installer.nsh 中引用的完全一致。
 * - Ghostscript 官方 Windows 安装器自 10.01 起禁用静默安装（/S 仍弹窗口），
 *   且官方不提供便携 zip。因此本脚本在“构建机”上下载官方安装器后，
 *   用构建机已装的 7-Zip 把它解压成便携目录树 embedded/ghostscript-portable/，
 *   安装器在用户机上只做目录拷贝，不运行 Ghostscript 安装器、不写注册表。
 *   构建机没有 7-Zip 时本脚本失败并给出手动解压说明，绝不产出残包。
 * - LibreOffice 为可选组件：缺失时 --check 只警告不失败；
 *   安装时用户也可选择不装（Office 转 PDF 功能将不可用）。
 * - Python whl 不在此下载：沿用仓库 deploy-package/ 中已跟踪的离线 whl，
 *   --check 会校验其存在与关键包齐全，缺失直接失败并列明。
 */
'use strict';

const fs = require('fs');
const path = require('path');
const https = require('https');
const { spawnSync } = require('child_process');

const APP_DIR = path.join(__dirname, '..');
const EMBEDDED_DIR = path.join(APP_DIR, 'embedded');
const DEPLOY_DIR = path.join(APP_DIR, 'deploy-package');
const JAR_PATH = path.join(APP_DIR, '..', 'doctrans-admin', 'target', 'doctrans-admin.jar');

// 与 installer.nsh 引用的文件名保持一致，改名必须两边同步。
const ARTIFACTS = [
  {
    file: '01_jdk-11.0.30.7-hotspot.zip',
    label: 'Temurin JDK 11.0.30+7 便携 zip（Eclipse Adoptium 官方 API）',
    url: 'https://api.adoptium.net/v3/binary/version/jdk-11.0.30%2B7/windows/x64/jdk/hotspot/normal/eclipse',
    magic: 'zip',
    minBytes: 50 * 1024 * 1024,
    required: true,
  },
  {
    file: '02_python-3.10.9-embed-amd64.zip',
    label: 'Python 3.10.9 嵌入版 zip（python.org 官方）',
    url: 'https://www.python.org/ftp/python/3.10.9/python-3.10.9-embed-amd64.zip',
    magic: 'zip',
    minBytes: 5 * 1024 * 1024,
    required: true,
  },
  {
    file: '04_Release-25.12.0-0.zip',
    label: 'Poppler 25.12.0 便携 zip（poppler-windows 官方发布）',
    url: 'https://github.com/oschwartz10612/poppler-windows/releases/download/v25.12.0-0/Release-25.12.0-0.zip',
    magic: 'zip',
    minBytes: 10 * 1024 * 1024,
    required: true,
  },
  {
    file: '05_LibreOffice_26.2.1_Win_x86-64.msi',
    label: 'LibreOffice 26.2.1 MSI（Document Foundation 官方，可选组件）',
    // 26.2.1 已不是当前 stable 版，固定走官方 old 归档路径；升级版本时改此处与文件名。
    url: 'https://download.documentfoundation.org/libreoffice/old/26.2.1/win/x86_64/LibreOffice_26.2.1_Win_x86-64.msi',
    magic: 'msi',
    minBytes: 100 * 1024 * 1024,
    required: false,
  },
  {
    file: '06_VC_redist.x64.exe',
    label: 'Visual C++ 2015-2022 x64 运行库（Microsoft 官方 aka.ms）',
    url: 'https://aka.ms/vs/17/release/vc_redist.x64.exe',
    magic: 'exe',
    minBytes: 5 * 1024 * 1024,
    required: true,
  },
  {
    file: '07_get-pip.py',
    label: 'get-pip.py（PyPA 官方，Python 3.10 通道；需配合 bootstrap/ 下 pip/setuptools/wheel 离线 wheel）',
    url: 'https://bootstrap.pypa.io/pip/3.10/get-pip.py',
    magic: 'text',
    minBytes: 100 * 1024,
    required: true,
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
  'pillow-',
];

function parseArgs(argv) {
  const opts = { check: false, force: false, libreoffice: true };
  for (const arg of argv) {
    if (arg === '--check') opts.check = true;
    else if (arg === '--force') opts.force = true;
    else if (arg === '--no-libreoffice') opts.libreoffice = false;
    else if (arg === '--help' || arg === '-h') {
      console.log('用法: node scripts/fetch-embedded.js [--check] [--force] [--no-libreoffice]');
      process.exit(0);
    } else {
      console.error(`[错误] 未知参数: ${arg}（可用: --check --force --no-libreoffice）`);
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
  if (magic === 'text') return head.toString('utf8').startsWith('#!');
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
    await fetchArtifact({ ...GS_INSTALLER, required: true }, force);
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

// get-pip.py --no-index 仍需解析 pip/setuptools/wheel 分发包，必须随包带离线 wheel。
const BOOTSTRAP_PACKAGES = ['pip', 'setuptools', 'wheel'];
const BOOTSTRAP_DIR = path.join(EMBEDDED_DIR, 'bootstrap');

function fetchJson(url) {
  return new Promise((resolve, reject) => {
    https.get(url, { headers: { 'User-Agent': 'DocTrans-fetch-embedded' } }, (res) => {
      if (res.statusCode !== 200) { res.resume(); reject(new Error(`HTTP ${res.statusCode}: ${url}`)); return; }
      let data = '';
      res.on('data', (c) => { data += c; });
      res.on('end', () => { try { resolve(JSON.parse(data)); } catch (e) { reject(e); } });
    }).on('error', reject);
  });
}

async function fetchBootstrapWheels(force) {
  fs.mkdirSync(BOOTSTRAP_DIR, { recursive: true });
  for (const pkg of BOOTSTRAP_PACKAGES) {
    const existing = fs.readdirSync(BOOTSTRAP_DIR).filter((n) => n.toLowerCase().startsWith(pkg + '-'));
    if (!force && existing.length > 0) { console.log(`[跳过] bootstrap/${existing[0]} 已存在`); continue; }
    const meta = await fetchJson(`https://pypi.org/pypi/${pkg}/json`);
    const file = (meta.urls || []).find((u) => u.filename.endsWith('-py3-none-any.whl'));
    if (!file) throw new Error(`PyPI 上未找到 ${pkg} 的 py3-none-any wheel`);
    console.log(`[下载] bootstrap/${file.filename}`);
    await download(file.url, path.join(BOOTSTRAP_DIR, file.filename), 10);
  }
}

function checkBootstrap(problems) {
  let names = [];
  try { names = fs.readdirSync(BOOTSTRAP_DIR).map((n) => n.toLowerCase()); } catch (e) { /* 目录不存在 */ }
  for (const pkg of BOOTSTRAP_PACKAGES) {
    if (!names.some((n) => n.startsWith(pkg + '-') && n.endsWith('.whl'))) {
      problems.push(`缺少 pip 引导离线 wheel: embedded/bootstrap/${pkg}-*.whl（get-pip --no-index 需要）`);
    }
  }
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
  const lower = wheels.map((name) => name.toLowerCase());
  for (const prefix of REQUIRED_WHEEL_PREFIXES) {
    if (!lower.some((name) => name.startsWith(prefix))) {
      problems.push(`deploy-package/ 缺少关键 Python 包: ${prefix}*.whl`);
    }
  }
  console.log(`[检查] deploy-package/ 共 ${wheels.length} 个 whl`);
}

// 返回 { problems, warnings }；problems 非空即构建必须失败（防残包）。
function collectProblems(opts) {
  const problems = [];
  const warnings = [];
  for (const artifact of ARTIFACTS) {
    if (!opts.libreoffice && !artifact.required) continue;
    const destPath = path.join(EMBEDDED_DIR, artifact.file);
    const ok = fileOk(destPath, artifact.minBytes) && magicOk(destPath, artifact.magic);
    if (ok) {
      console.log(`[OK] embedded/${artifact.file}`);
    } else if (artifact.required) {
      problems.push(`缺少必需离线包: embedded/${artifact.file}（${artifact.label}）`);
    } else {
      warnings.push(
        `可选组件缺失: embedded/${artifact.file}（${artifact.label}）；` +
        '安装包将不含 LibreOffice，Office 转 PDF 不可用。运行 npm run fetch-embedded 可补齐。'
      );
    }
  }
  if (fileOk(GS_MARKER, 1024)) {
    console.log('[OK] embedded/ghostscript-portable/bin/gswin64c.exe');
  } else {
    problems.push('缺少必需离线包: embedded/ghostscript-portable/bin/gswin64c.exe（Ghostscript 便携目录树）');
  }
  checkWheels(problems);
  checkBootstrap(problems);
  if (fileOk(JAR_PATH, 1024)) {
    console.log('[OK] doctrans-admin/target/doctrans-admin.jar');
  } else {
    problems.push('缺少后端 JAR: doctrans-admin/target/doctrans-admin.jar（请先在仓库根目录执行 mvn package）');
  }
  return { problems, warnings };
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  fs.mkdirSync(EMBEDDED_DIR, { recursive: true });

  if (!opts.check) {
    for (const artifact of ARTIFACTS) {
      if (!opts.libreoffice && !artifact.required) {
        console.log(`[跳过] ${artifact.file}（--no-libreoffice）`);
        continue;
      }
      await fetchArtifact(artifact, opts.force);
    }
    await fetchGhostscriptPortable(opts.force);
    await fetchBootstrapWheels(opts.force);
  }

  const { problems, warnings } = collectProblems(opts);
  for (const warning of warnings) console.warn(`[警告] ${warning}`);
  if (problems.length > 0) {
    console.error('\n[失败] 离线依赖不完整，拒绝继续构建（避免打出残包）：');
    for (const problem of problems) console.error(`  - ${problem}`);
    console.error('补齐方法: 在 electron-app 目录运行 npm run fetch-embedded（需联网，仅构建机需要）');
    process.exit(1);
  }
  console.log(opts.check ? '[通过] 离线依赖完整，可以构建。' : '[通过] 离线依赖已备齐，可以构建。');
}

main().catch((err) => {
  console.error(`[失败] ${err.message}`);
  process.exit(1);
});
