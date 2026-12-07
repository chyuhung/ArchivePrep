// ===== 模式切换 =====
let currentMode = 'sorter';

// Go 侧的绑定是异步的：每次调用都返回 Promise。凡是需要取值的地方必须 await，
// 否则拿到的是 Promise 对象（表现为“点了没反应”或输入框里出现 [object Promise]）。
// 这里兜住未捕获的异常，让失败写进运行日志而不是无声消失。
window.addEventListener('error', e => {
  if (typeof appendLog === 'function') appendLog('界面脚本错误：' + (e.message || e), 'error');
});
window.addEventListener('unhandledrejection', e => {
  if (typeof appendLog === 'function') appendLog('界面脚本错误：' + (e.reason && e.reason.message ? e.reason.message : e.reason), 'error');
});
function switchMode(mode) {
  currentMode = mode;
  // 供 CSS 判断当前登记册：压缩源在整理模式下不属于本次操作，置灰示弱。
  document.getElementById('app').dataset.mode = mode;
  document.getElementById('mode-sorter').classList.toggle('hidden', mode !== 'sorter');
  document.getElementById('mode-compress').classList.toggle('hidden', mode !== 'compress');
  document.getElementById('modeBtnSorter').classList.toggle('active', mode === 'sorter');
  document.getElementById('modeBtnCompress').classList.toggle('active', mode === 'compress');
  // 主操作按钮统一在底部操作栏，按模式切换显示
  document.getElementById('btnStart').classList.toggle('hidden', mode !== 'compress');
  document.getElementById('btnOrganize').classList.toggle('hidden', mode !== 'sorter');
  applyModeAvailability();
  if (mode === 'sorter') {
    // 灯箱刚显示出来才有尺寸，等一帧再按实际能放下的格数重排。
    requestAnimationFrame(() => relayoutGrid());
  }
}

// 压缩专用控件：整理模式下置灰且真正 disabled（点不动、也 Tab 不到）。
// 「输出目录」两种模式共用（整理也要往那里写），所以始终可点。
const COMPRESS_ONLY_IDS = [
  'srcPath', 'btnBrowseSrcDir', 'btnBrowseSrcFile', 'btnClearSrc',
  'chkOutputToSource', 'chkPreserveStructure', 'chkRecursive', 'chkOverwrite'
];

function applyModeAvailability() {
  const off = currentMode !== 'compress';
  COMPRESS_ONLY_IDS.forEach(id => {
    const el = document.getElementById(id);
    if (el) el.disabled = off;
  });
}
document.getElementById('modeBtnSorter').addEventListener('click', () => switchMode('sorter'));
document.getElementById('modeBtnCompress').addEventListener('click', () => switchMode('compress'));
applyModeAvailability();

// 窗口尺寸变化：灯箱能放的格数变了就重排（防抖，避免拖动窗口时反复重画）
let gridResizeTimer = 0;
window.addEventListener('resize', () => {
  clearTimeout(gridResizeTimer);
  gridResizeTimer = setTimeout(() => {
    const next = measureGrid();
    if (next && next !== pageSize) relayoutGrid();
  }, 160);
});

// ===== 标签页（压缩模式） =====
document.querySelectorAll('.tab-btn').forEach(btn => {
  btn.addEventListener('click', () => {
    document.querySelectorAll('.tab-btn').forEach(b => b.classList.remove('active'));
    document.querySelectorAll('.tab-content').forEach(c => c.classList.remove('active'));
    btn.classList.add('active');
    document.getElementById('tab-' + btn.dataset.tab).classList.add('active');
  });
});

// ===== 滑块联动 =====
function paintSlider(slider) {
  const min = parseFloat(slider.min) || 0;
  const max = parseFloat(slider.max) || 100;
  const pct = ((parseFloat(slider.value) - min) / Math.max(1, max - min)) * 100;
  slider.style.setProperty('--fill', pct + '%');
}
function bindSlider(sliderId, valId, suffix, formatter) {
  const slider = document.getElementById(sliderId);
  const val = document.getElementById(valId);
  const update = () => {
    val.textContent = formatter ? formatter(slider.value) : slider.value + (suffix || '');
    paintSlider(slider);
  };
  slider.addEventListener('input', update);
  update();
}
bindSlider('ratioSlider', 'ratioVal', '%');
bindSlider('qualitySlider', 'qualityVal', '');
bindSlider('crfSlider', 'crfVal', '');
document.getElementById('maxSlider').addEventListener('input', e => {
  const v = parseInt(e.target.value);
  document.getElementById('maxVal').textContent = v <= 0 ? '不限制' : v + ' px';
  paintSlider(e.target);
});
paintSlider(document.getElementById('maxSlider'));

// ===== 媒体类型复选框 =====
const extConfig = [
  { kind: 'image', title: '图片', exts: [
    {key:'.jpg', label:'jpg/jpeg'}, {key:'.png', label:'png'}, {key:'.gif', label:'gif'},
    {key:'.bmp', label:'bmp'}, {key:'.tif', label:'tif'}, {key:'.tiff', label:'tiff'}, {key:'.webp', label:'webp'}
  ]},
  { kind: 'raw', title: 'RAW', exts: [
    {key:'.arw', label:'arw/sr2'}, {key:'.cr2', label:'cr2/cr3'}, {key:'.nef', label:'nef/nrw'},
    {key:'.dng', label:'dng/raw'}, {key:'.raf', label:'raf'}, {key:'.orf', label:'orf'},
    {key:'.rw2', label:'rw2/rwz'}, {key:'.pef', label:'pef/ptx'}
  ]},
  { kind: 'video', title: '视频', exts: [
    {key:'.mp4', label:'mp4/m4v'}, {key:'.mov', label:'mov'}, {key:'.mkv', label:'mkv'},
    {key:'.webm', label:'webm'}, {key:'.avi', label:'avi'}, {key:'.ts', label:'ts/m2ts'}
  ]},
  { kind: 'audio', title: '音频', exts: [
    {key:'.mp3', label:'mp3'}, {key:'.m4a', label:'m4a'}, {key:'.aac', label:'aac'},
    {key:'.flac', label:'flac'}, {key:'.wav', label:'wav'}, {key:'.ogg', label:'ogg/oga'},
    {key:'.opus', label:'opus'}, {key:'.wma', label:'wma'}
  ]}
];

const extGroupsEl = document.getElementById('extGroups');
extConfig.forEach(grp => {
  const div = document.createElement('div');
  div.className = 'ext-group';
  div.id = 'ext_group_' + grp.kind;
  div.innerHTML = `<div class="ext-group-title"><span class="ext-toggle">▼</span>${grp.title}</div>`;
  const boxes = document.createElement('div');
  boxes.className = 'ext-boxes';
  grp.exts.forEach(e => {
    const lbl = document.createElement('label');
    lbl.className = 'ext-box';
    lbl.innerHTML = `<input type="checkbox" data-kind="${grp.kind}" data-ext="${e.key}" checked> ${e.label}`;
    boxes.appendChild(lbl);
  });
  div.appendChild(boxes);
  const custom = document.createElement('div');
  custom.className = 'ext-custom';
  custom.innerHTML = `<label>自定义:</label><input type="text" data-kind="${grp.kind}" class="ext-custom-input" placeholder="逗号分隔，如 .heic,.avif">`;
  div.appendChild(custom);
  extGroupsEl.appendChild(div);
});

// ===== 分组状态与上下文置灰 =====
window.applyExtState = function(kind, ext, checked) {
  document.querySelectorAll('.ext-box input[data-ext="' + ext + '"]').forEach(cb => { cb.checked = checked; });
  refreshExtGroups();
};

window.refreshExtGroups = function() {
  ['image', 'raw', 'video', 'audio'].forEach(kind => {
    const g = document.getElementById('ext_group_' + kind);
    if (!g) return;
    const boxes = g.querySelectorAll('.ext-box input');
    let any = false, all = boxes.length > 0;
    boxes.forEach(cb => { if (cb.checked) any = true; else all = false; });
    g.classList.toggle('all-on', all);
    g.classList.toggle('some-on', any && !all);
    g.classList.toggle('all-off', !any);
  });
  refreshContext();
  if (window.updateParamSummary) window.updateParamSummary();
};

// ffmpeg 是否可用。上下文置灰、参数摘要、提交配置三处都用这一个判断：
// 之前摘要用“状态为可用”、置灰用“路径非空且可用”，口径不一，会出现
// “界面说本次跳过、实际仍把视频/音频提交上去”的情况。
function ffmpegAvailable() {
  const el = document.getElementById('tool_ffmpeg');
  const st = document.getElementById('status_ffmpeg');
  return !!(el && el.value.trim() !== '' && st && st.className.includes('ok'));
}

window.refreshContext = function() {
  const ffmpegOk = ffmpegAvailable();
  const videoGroup = document.getElementById('ext_group_video');
  const audioGroup = document.getElementById('ext_group_audio');
  const videoOn = !!(videoGroup && videoGroup.querySelectorAll('.ext-box input:checked').length > 0);
  const audioOn = !!(audioGroup && audioGroup.querySelectorAll('.ext-box input:checked').length > 0);
  const videoParams = document.getElementById('param-group-video');
  const audioParams = document.getElementById('param-group-audio');
  if (videoParams) videoParams.classList.toggle('disabled', !(videoOn && ffmpegOk));
  if (audioParams) audioParams.classList.toggle('disabled', !(audioOn && ffmpegOk));
  ['video', 'audio'].forEach(kind => {
    const g = document.getElementById('ext_group_' + kind);
    if (g) g.classList.toggle('disabled', !ffmpegOk);
  });
  // 文件大小四行跟着类型勾选走：没勾选的类型填了也不会被处理，直接禁掉更直观。
  document.querySelectorAll('.size-row').forEach(row => {
    const kind = row.dataset.kind;
    const g = document.getElementById('ext_group_' + kind);
    const picked = !!(g && g.querySelectorAll('.ext-box input:checked').length > 0);
    const usable = picked && (kind === 'image' || kind === 'raw' || ffmpegOk);
    row.classList.toggle('disabled', !usable);
    row.querySelectorAll('input').forEach(inp => { inp.disabled = !usable; });
  });
  // ffmpeg 状态变化会影响“本次”摘要里说的内容，顺手同步一次。
  if (window.updateParamSummary) window.updateParamSummary();
};

// ===== 参数摘要：把这次要执行的参数写成一句话 =====
function initParamSummary() {
  const el = document.getElementById('paramSummary');
  if (!el) return;
  const on = kind => {
    const g = document.getElementById('ext_group_' + kind);
    return !!(g && g.querySelectorAll('.ext-box input:checked').length > 0);
  };
  const val = id => {
    const e = document.getElementById(id);
    return e ? e.value : '';
  };
  const ffmpegReady = ffmpegAvailable;
  window.updateParamSummary = function() {
    const parts = [];
    if (on('image') || on('raw')) {
      const maxDim = parseInt(val('maxSlider'), 10) || 0;
      parts.push('图片 ' + val('ratioSlider') + '% · 质量 ' + val('qualitySlider') +
        ' · ' + (maxDim > 0 ? '最长边 ' + maxDim + 'px' : '原尺寸') +
        ' · ' + (val('imageFormat') ? val('imageFormat') : '原格式'));
    }
    // 勾了视频/音频但 ffmpeg 不可用时，别承诺做不到的事。
    if ((on('video') || on('audio')) && !ffmpegReady()) {
      parts.push('视频/音频缺 ffmpeg，本次跳过');
    } else {
      if (on('video')) {
        const copy = document.getElementById('chkAudioCopy');
        parts.push('视频 CRF ' + val('crfSlider') + (copy && copy.checked ? ' · 音频直拷' : ''));
      }
      if (on('audio')) {
        parts.push('音频 ' + val('audioFormat') + ' ' + val('audioBitrate') + ' kbps');
      }
    }
    el.textContent = parts.length ? parts.join('　｜　') : '还没有选中任何媒体类型';
  };
  const tab = document.getElementById('tab-params');
  tab.addEventListener('input', window.updateParamSummary);
  tab.addEventListener('change', window.updateParamSummary);
  window.updateParamSummary();
}

document.querySelectorAll('.ext-group-title').forEach(title => {
  title.addEventListener('click', () => {
    const group = title.parentElement;
    const checks = group.querySelectorAll('.ext-box input');
    const allChecked = Array.from(checks).every(c => c.checked);
    checks.forEach(c => c.checked = !allChecked);
    title.querySelector('.ext-toggle').textContent = allChecked ? '▶' : '▼';
    group.classList.toggle('collapsed', allChecked);
    refreshExtGroups();
  });
});
refreshExtGroups();
initParamSummary();

// ===== 依赖工具 =====
const tools = [
  { key: 'ffmpeg', label: 'ffmpeg', required: true },
  { key: 'ffprobe', label: 'ffprobe', required: false },
  { key: 'dcraw', label: 'dcraw', required: false },
  { key: 'magick', label: 'magick', required: false }
];
const toolRowsEl = document.getElementById('toolRows');
tools.forEach(t => {
  const row = document.createElement('div');
  row.className = 'tool-row';
  row.innerHTML = `
    <label>${t.label}</label>
    <input type="text" class="path-input" id="tool_${t.key}" placeholder="自动检测或手动指定路径" readonly data-auto="0" title="${t.label}路径">
    <button class="btn btn-sm" data-tool="${t.key}">浏览…</button>
    <span class="tool-status" id="status_${t.key}">检测中…</span>
  `;
  toolRowsEl.appendChild(row);
  row.querySelector('button').addEventListener('click', () => {
    window.browseTool(t.key);
  });
});

// ===== 拖放（两种模式共用：填入压缩源与整理源） =====
document.addEventListener('dragover', e => { e.preventDefault(); document.body.classList.add('drag-over'); });
document.addEventListener('dragleave', e => { if (e.target === document.documentElement) document.body.classList.remove('drag-over'); });
document.addEventListener('drop', e => {
  e.preventDefault();
  document.body.classList.remove('drag-over');
  const files = Array.from(e.dataTransfer.files || []);
  if (files.length === 0) return;
  // WebView2 不向页面暴露拖入文件的真实路径（File.path 是 Electron 的扩展，
  // 这里恒为 undefined）。取不到路径时说清楚，而不是静默什么都不发生。
  const paths = files.map(f => f.path).filter(p => typeof p === 'string' && p);
  if (paths.length === 0) {
    appendLog('拖放未生效：当前窗口读不到拖入文件的路径，请用「文件夹…」按钮选择', 'warn');
    return;
  }
  window.onDropFiles(paths);
  // 整理模式的源也同步：拖入文件夹时取目录，拖入文件时取其所在目录。
  const dirs = paths.filter(p => !/\.[a-z0-9]{2,5}$/i.test(p));
  if (dirs.length > 0) {
    document.getElementById('sorterSrc').value = dirs[0];
  } else if (paths.length > 0 && currentMode === 'sorter') {
    // 拖入的是文件：取第一个文件所在目录作为整理源。
    document.getElementById('sorterSrc').value = paths[0].replace(/\/[^\/]*$/, '');
  }
});

// ===== 按钮绑定（压缩模式） =====
document.getElementById('btnBrowseSrcDir').addEventListener('click', async () => {
  const p = await window.browseSrcDir();
  if (p) setSrcPath(p);
});
document.getElementById('btnBrowseSrcFile').addEventListener('click', async () => {
  const p = await window.browseSrcFile();
  if (p) setSrcPath(p);
});
document.getElementById('btnBrowseDst').addEventListener('click', async () => {
  const p = await window.browseDst();
  if (p) document.getElementById('dstPath').value = p;
});
document.getElementById('btnClearSrc').addEventListener('click', () => window.clearSrc());
document.getElementById('btnReDetect').addEventListener('click', () => window.reDetect());
document.getElementById('btnCopyLog').addEventListener('click', () => {
  const text = document.getElementById('logView').textContent;
  // 剪贴板 API 在 WebView2 里可能因权限被拒；失败要提示，不能静默。
  navigator.clipboard.writeText(text).catch(() => {
    appendLog('复制失败：剪贴板不可用，请手动选中文本复制', 'warn');
  });
});
document.getElementById('btnClearLog').addEventListener('click', () => {
  document.getElementById('logView').textContent = '';
});
document.getElementById('btnToggleLog').addEventListener('click', () => {
  const sec = document.querySelector('.log-section');
  sec.classList.toggle('collapsed');
  document.getElementById('logToggleText').textContent = sec.classList.contains('collapsed') ? '展开' : '收起';
});
document.getElementById('btnSelectAllFilter').addEventListener('click', () => {
  document.querySelectorAll('#extGroups .ext-box input').forEach(cb => { cb.checked = true; });
  refreshExtGroups();
});
document.getElementById('btnSelectNoneFilter').addEventListener('click', () => {
  document.querySelectorAll('#extGroups .ext-box input').forEach(cb => { cb.checked = false; });
  refreshExtGroups();
});
document.getElementById('btnOpenOut').addEventListener('click', () => window.openOut());
document.getElementById('btnStart').addEventListener('click', () => {
  const running = document.getElementById('btnStart').dataset.running === 'true';
  if (running) {
    window.startWithConfig('cancel');
    return;
  }
  const cfg = collectConfig();
  const sizeErr = sizeRangeError(cfg);
  if (sizeErr) { alert(sizeErr); return; }
  window.startWithConfig(JSON.stringify(cfg));
});

document.getElementById('linkFfmpeg').addEventListener('click', e => { e.preventDefault(); window.openUrl('https://www.gyan.dev/ffmpeg/builds/'); });
document.getElementById('linkMagick').addEventListener('click', e => { e.preventDefault(); window.openUrl('https://imagemagick.org/download/'); });
document.getElementById('linkDcraw').addEventListener('click', e => { e.preventDefault(); window.openUrl('https://github.com/ncruces/dcraw/releases'); });

// ===== 整理模式 =====
// 每页数量不再写死：按灯箱当前能放下的「列 × 行」算，铺满一屏再翻页。
// 行高在 150~210px 之间取舍，尽量让最后一行正好落在灯箱底边。
const ROW_PREF = 168;
const ROW_MIN = 148;
const ROW_MAX = 216;
const GRID_GAP = 1;
let pageSize = 24;
let photoItems = [];        // 全部扫描结果
let photoSelection = {};    // path -> true
let photoPage = 0;
let photoAnchor = -1;       // Shift 范围选择锚点
let lastScannedSrc = '';    // 最近一次成功扫描的源目录（空 = 还没扫过）

// ===== 日期目录格式 =====
// 界面只收集「占位符格式串」，真正的渲染交给 Go（previewDateFmt），
// 这样示例与实际落盘用的是同一套规则，不会出现"预览一层、落地另一层"。
const dateFmtInput = document.getElementById('sorterDateFmt');
const dateFmtPreview = document.getElementById('dateFmtPreview');
const DATE_FMT_TOKENS = /\{(yyyy|yy|mm|m|dd|d)\}/i;
let dateFmtTimer = 0;

function todayISO() {
  const d = new Date();
  return d.getFullYear() + '-' +
    String(d.getMonth() + 1).padStart(2, '0') + '-' +
    String(d.getDate()).padStart(2, '0');
}

// 示例优先用已勾选（或已扫描）照片的真实日期，其次今天。
function samplePhotoDate() {
  const paths = Object.keys(photoSelection);
  const pick = paths.length
    ? photoItems.find(it => it.path === paths[0])
    : photoItems.find(it => it.date);
  return pick && pick.date ? pick.date : todayISO();
}

async function refreshDateFmtPreview() {
  const pattern = dateFmtInput.value;
  const hasToken = DATE_FMT_TOKENS.test(pattern);
  let out = null;
  try {
    out = await window.previewDateFmt(pattern, samplePhotoDate());
  } catch (e) {
    out = null; // 绑定不可用（例如在浏览器里预览界面）：保持中性，别误报格式错
  }
  if (out === null) {
    dateFmtPreview.classList.remove('bad');
    dateFmtPreview.textContent = '→ 年-月';
    return;
  }
  if (!out) {
    dateFmtPreview.classList.add('bad');
    dateFmtPreview.textContent = '→ 格式无效，按年-月归档';
    return;
  }
  dateFmtPreview.classList.toggle('bad', !hasToken);
  dateFmtPreview.textContent = (hasToken ? '→ ' : '→ 全部同级 · ') + out + '/';
  dateFmtPreview.title = '整理后照片会放进「' + out + '」这一层目录';
}

function scheduleDateFmtPreview() {
  clearTimeout(dateFmtTimer);
  dateFmtTimer = setTimeout(refreshDateFmtPreview, 140);
}

dateFmtInput.addEventListener('input', scheduleDateFmtPreview);
dateFmtInput.addEventListener('change', refreshDateFmtPreview);
// 恢复设置时由 Go 调用：旧版存的 "2026-01" 之类已在 Go 侧归一化成占位符格式。
window.setDateFmt = function (v) {
  dateFmtInput.value = (v === null || v === undefined) ? '' : String(v);
  refreshDateFmtPreview();
};

// 启动时先按今天算一个示例，等扫描到照片后再换成真实日期。
refreshDateFmtPreview();

document.getElementById('btnSorterBrowse').addEventListener('click', async () => {
  // 复用文件夹选择：借道压缩的浏览（Go 绑定），取目录
  const p = await window.browseSrcDir();
  if (!p) return;
  document.getElementById('sorterSrc').value = p;
  // 换了源目录，旧的扫描结果就不作数了：清掉，等用户按「扫描照片」。
  // （同目录重扫时保留也无意义，避免旧列表与新模式混在一起。）
  if (p !== lastScannedSrc) clearScanResult();
});

// 清除整理源：与压缩源的 X 一致，一次清掉源路径、扫描结果、勾选与灯箱。
function clearScanResult() {
  photoItems = [];
  photoSelection = {};
  photoPage = 0;
  photoAnchor = -1;
  lastScannedSrc = '';
  const grid = document.getElementById('photoGrid');
  grid.innerHTML = '';
  grid.classList.add('empty');
  updatePageLabel();
}

document.getElementById('btnClearSorterSrc').addEventListener('click', () => {
  document.getElementById('sorterSrc').value = '';
  clearScanResult();
  appendLog('已清除整理源与扫描结果', 'info');
});

// 勾选「包含子文件夹」后就地重扫：用户不必再点一次「扫描照片」，
// 子目录里的照片会直接出现在灯箱里。
document.getElementById('sorterRecursive').addEventListener('change', () => {
  const src = document.getElementById('sorterSrc').value.trim();
  if (!src || !lastScannedSrc) return;
  document.getElementById('btnScan').click();
});

document.getElementById('btnScan').addEventListener('click', async () => {
  const src = document.getElementById('sorterSrc').value.trim();
  if (!src) { alert('请先选择要整理的源文件夹（点“浏览…”或拖入窗口）。'); return; }
  const recursive = document.getElementById('sorterRecursive').checked;
  appendLog('正在扫描：' + src, 'info');
  setProgress(0, '扫描中…');
  // 扫描走 Go 绑定，必须 await；失败时给出原因，而不是停在“扫描中…”。
  let items = [];
  try {
    const raw = await window.scanPhotos(src, recursive);
    // 空串表示“这次没扫”（例如有任务正在运行）：保持现有列表，别清空灯箱。
    if (raw === null || raw === undefined || raw === '') {
      setProgress(0, '未扫描');
      return;
    }
    items = JSON.parse(raw) || [];
  } catch (e) {
    appendLog('扫描失败：' + (e && e.message ? e.message : e), 'error');
    setProgress(0, '扫描失败');
    return;
  }
  photoItems = items;
  photoSelection = {};
  items.forEach(it => { if (!it.isDuplicate) photoSelection[it.path] = true; });
  photoPage = 0;
  photoAnchor = -1;
  lastScannedSrc = src;
  renderPhotoGrid();
  const dupCount = items.filter(i => i.isDuplicate).length;
  const noDate = items.filter(i => !i.date).length;
  appendLog('扫描完成：共 ' + items.length + ' 张（重复 ' + dupCount + '，无有效日期 ' + noDate + '）', 'success');
  // 0 张时别只报个数：最常见的原因是照片在子文件夹里，而「包含子文件夹」没勾。
  if (items.length === 0) {
    appendLog(recursive
      ? '该目录（含子文件夹）没有可识别的照片格式'
      : '该目录第一层没有照片；照片可能在子文件夹里，勾选「包含子文件夹」再扫描一次', 'warn');
  }
  setProgress(items.length ? 100 : 0, '共 ' + items.length + ' 张');
  // 有真实日期了，日期目录示例换成这张照片算出来的目录。
  refreshDateFmtPreview();
});

// measureGrid 量出灯箱能放几列几行，并顺手把行高调到正好铺满。
// 返回每页可放张数；容器还没布局好（隐藏中）时返回 0，表示"这次别改"。
function measureGrid() {
  const grid = document.getElementById('photoGrid');
  if (grid.classList.contains('empty')) return 0;
  const rect = grid.getBoundingClientRect();
  if (rect.height < 60 || rect.width < 60) return 0;
  const cols = getComputedStyle(grid).gridTemplateColumns.split(' ').filter(Boolean).length;
  if (!cols) return 0;
  const availH = rect.height - 2; // 上下 padding 各 1px
  let rows = Math.max(1, Math.round(availH / (ROW_PREF + GRID_GAP)));
  let rowH = (availH - (rows - 1) * GRID_GAP) / rows;
  if (rowH > ROW_MAX && rows > 1) {
    rows = Math.max(1, Math.ceil(availH / (ROW_MAX + GRID_GAP)));
    rowH = (availH - (rows - 1) * GRID_GAP) / rows;
  }
  rowH = Math.max(ROW_MIN, Math.min(ROW_MAX, rowH));
  grid.style.gridTemplateRows = 'repeat(' + rows + ', ' + Math.floor(rowH) + 'px)';
  grid.style.gridAutoRows = Math.floor(rowH) + 'px';
  return cols * rows;
}

// 窗口尺寸变化 / 切回整理模式时重排：页大小变了就重画，
// 并把"当前页第一张"仍放在页首，别让用户跟丢位置。
function relayoutGrid() {
  const keepFirst = photoPage * pageSize;
  const next = measureGrid();
  if (!next) return;
  pageSize = next;
  photoPage = Math.floor(keepFirst / pageSize);
  if (photoItems.length) renderPhotoGrid();
}

function renderPhotoGrid() {
  const grid = document.getElementById('photoGrid');
  grid.classList.toggle('empty', photoItems.length === 0);
  // 先清空再量：旧内容撑出的滚动条会让可用宽度少一截，量出来的列数会偏少。
  grid.innerHTML = '';
  if (photoItems.length === 0) {
    updatePageLabel();
    return;
  }
  // 按灯箱实际尺寸定页大小，再决定这一页放几张。
  const next = measureGrid();
  if (next && next !== pageSize) {
    const keepFirst = photoPage * pageSize;
    pageSize = next;
    photoPage = Math.floor(keepFirst / pageSize);
  }
  const pages = Math.max(1, Math.ceil(photoItems.length / pageSize));
  if (photoPage >= pages) photoPage = pages - 1;
  const start = photoPage * pageSize;
  const pageItems = photoItems.slice(start, start + pageSize);
  pageItems.forEach((it, i) => {
    const idx = start + i;
    const cell = document.createElement('div');
    cell.className = 'photo-cell' + (photoSelection[it.path] ? ' selected' : '');
    cell.dataset.idx = idx;

    const thumb = document.createElement('div');
    thumb.className = 'photo-thumb';
    const img = document.createElement('img');
    img.loading = 'lazy';
    img.alt = it.name;
    thumb.appendChild(img);
    loadThumb(img, it.path);
    if (it.isDuplicate) {
      const badge = document.createElement('span');
      badge.className = 'photo-dup-badge';
      badge.textContent = '重复';
      thumb.appendChild(badge);
    }
    const check = document.createElement('span');
    check.className = 'photo-check';
    check.innerHTML = '<svg class="icon"><use href="#i-check" xlink:href="#i-check"/></svg>';
    thumb.appendChild(check);
    cell.appendChild(thumb);

    const meta = document.createElement('div');
    meta.className = 'photo-meta';
    const line = document.createElement('div');
    line.className = 'photo-line';
    const name = document.createElement('div');
    name.className = 'photo-name';
    name.textContent = it.name;
    name.title = it.path;
    // 帧号：印样上的行号，跨页连续。
    const frame = document.createElement('span');
    frame.className = 'photo-frame';
    frame.textContent = String(idx + 1).padStart(3, '0');
    line.appendChild(name);
    line.appendChild(frame);
    const date = document.createElement('div');
    date.className = 'photo-date' + (it.date ? '' : ' no-date');
    if (it.date) {
      // 日期本身用等宽数字；来源只在不是 EXIF 时标出——那是"推定"的日期。
      const dateVal = document.createElement('span');
      dateVal.className = 'photo-date-val';
      dateVal.textContent = it.date;
      date.appendChild(dateVal);
      if (it.dateSource && it.dateSource !== 'EXIF') {
        const src = document.createElement('span');
        src.className = 'photo-date-src';
        src.textContent = it.dateSource;
        src.title = '该日期取自 ' + it.dateSource + '，不是拍摄时间';
        date.appendChild(src);
      }
    } else {
      date.textContent = '无有效日期';
    }
    meta.appendChild(line);
    meta.appendChild(date);
    cell.appendChild(meta);

    cell.addEventListener('click', e => onPhotoClick(idx, e.shiftKey));
    cell.addEventListener('dblclick', () => previewPhoto(it));
    // 键盘也能勾选：空格/回车切换本帧，Tab 逐帧走。
    cell.tabIndex = 0;
    cell.setAttribute('role', 'checkbox');
    cell.setAttribute('aria-checked', photoSelection[it.path] ? 'true' : 'false');
    cell.addEventListener('keydown', e => {
      if (e.key === ' ' || e.key === 'Enter') {
        e.preventDefault();
        onPhotoClick(idx, false);
      }
    });
    grid.appendChild(cell);
  });
  updatePageLabel();
}

function loadThumb(imgEl, path) {
  let tries = 0;
  // getThumb 首次调用常常返回空串（缓存里还没生成），所以要重试；
  // 但返回值是 Promise，必须 await 才能判断是不是真的有图。
  const tick = async () => {
    let url = '';
    try {
      url = (await window.getThumb(path)) || '';
    } catch (e) {
      url = '';
    }
    if (url) {
      imgEl.src = url;
    } else if (tries++ < 20) {
      setTimeout(tick, 300);
    } else {
      imgEl.outerHTML = '<span class="thumb-ph">无法预览</span>';
    }
  };
  tick();
}

function onPhotoClick(idx, shift) {
  const it = photoItems[idx];
  if (shift && photoAnchor >= 0) {
    const lo = Math.min(photoAnchor, idx), hi = Math.max(photoAnchor, idx);
    for (let i = lo; i <= hi; i++) photoSelection[photoItems[i].path] = true;
  } else {
    photoAnchor = idx;
    if (photoSelection[it.path]) delete photoSelection[it.path];
    else photoSelection[it.path] = true;
  }
  // 局部更新该页单元格样式
  document.querySelectorAll('.photo-cell').forEach(c => {
    const i = parseInt(c.dataset.idx);
    const on = !!photoSelection[photoItems[i].path];
    c.classList.toggle('selected', on);
    c.setAttribute('aria-checked', on ? 'true' : 'false');
  });
}

function pageCount() {
  return Math.max(1, Math.ceil(photoItems.length / pageSize));
}

function updatePageLabel() {
  const pages = pageCount();
  const jump = document.getElementById('pageJump');
  jump.value = photoPage + 1;
  jump.max = pages;
  jump.disabled = pages <= 1;
  document.getElementById('pageTotal').textContent = pages;
  document.getElementById('pageLabel').textContent = '已选 ' + Object.keys(photoSelection).length + ' 张';
}

// 跳到第 n 页（1 起，越界自动夹到范围内）
function gotoPage(n) {
  const pages = pageCount();
  const target = Math.min(pages, Math.max(1, Math.floor(n) || 1)) - 1;
  if (target === photoPage) { updatePageLabel(); return; }
  photoPage = target;
  renderPhotoGrid();
}

document.getElementById('btnPrevPage').addEventListener('click', () => gotoPage(photoPage));
document.getElementById('btnNextPage').addEventListener('click', () => gotoPage(photoPage + 2));
const pageJumpEl = document.getElementById('pageJump');
pageJumpEl.addEventListener('change', () => gotoPage(parseInt(pageJumpEl.value, 10)));
pageJumpEl.addEventListener('keydown', e => {
  if (e.key === 'Enter') { e.preventDefault(); gotoPage(parseInt(pageJumpEl.value, 10)); pageJumpEl.blur(); }
});

document.getElementById('btnSelectAll').addEventListener('click', () => {
  photoItems.forEach(it => { photoSelection[it.path] = true; });
  document.querySelectorAll('.photo-cell').forEach(c => { c.classList.add('selected'); c.setAttribute('aria-checked', 'true'); });
  updatePageLabel();
});
document.getElementById('btnSelectNone').addEventListener('click', () => {
  photoSelection = {};
  document.querySelectorAll('.photo-cell').forEach(c => { c.classList.remove('selected'); c.setAttribute('aria-checked', 'false'); });
  updatePageLabel();
});
document.getElementById('btnSelectNonDup').addEventListener('click', () => {
  photoSelection = {};
  photoItems.forEach(it => { if (!it.isDuplicate) photoSelection[it.path] = true; });
  document.querySelectorAll('.photo-cell').forEach(c => {
    const i = parseInt(c.dataset.idx);
    const on = !!photoSelection[photoItems[i].path];
    c.classList.toggle('selected', on);
    c.setAttribute('aria-checked', on ? 'true' : 'false');
  });
  updatePageLabel();
});

document.getElementById('btnOrganize').addEventListener('click', () => {
  const paths = Object.keys(photoSelection);
  if (paths.length === 0) { alert('请先勾选要整理的照片。'); return; }
  const dest = document.getElementById('dstPath').value.trim();
  if (!dest) { alert('请先在上方“输出”选择输出目录。'); return; }
  const cfg = {
    dest: dest,
    dateFmt: dateFmtInput.value.trim(),
    byType: document.getElementById('sorterByType').checked,
    copy: document.getElementById('sorterCopy').checked,
    paths: paths
  };
  appendLog('开始整理 ' + paths.length + ' 张到 ' + dest +
    (cfg.dateFmt ? '（日期目录 ' + cfg.dateFmt + '）' : ''), 'info');
  setProgress(0, '整理中…');
  // 按钮状态由 Go 在参数校验通过后设置，避免校验失败时按钮永久停在“整理中…”。
  window.organizePhotos(JSON.stringify(cfg));
});

// 整理完成/失败回调：Go 侧返回本次成功移动的路径；复制模式下源文件仍在，保留列表。
window.onOrganizeDone = function(movedPaths, copyMode) {
  // 先复位按钮：即使后面重画网格出错，也不能把界面卡在“整理中…”。
  document.getElementById('btnOrganizeText').textContent = '开始整理';
  document.getElementById('btnOrganize').dataset.running = 'false';
  if (Array.isArray(movedPaths) && movedPaths.length > 0 && !copyMode) {
    const gone = new Set(movedPaths);
    photoItems = photoItems.filter(it => !gone.has(it.path));
    gone.forEach(p => { delete photoSelection[p]; });
  }
  // 页大小是动态算出来的，页数要用同一个函数，别再用写死的常量。
  const pages = pageCount();
  if (photoPage >= pages) photoPage = pages - 1;
  renderPhotoGrid();
  setProgress(100, photoItems.length ? '已选 ' + Object.keys(photoSelection).length + ' 张' : '整理完成');
};

document.getElementById('btnDeleteDup').addEventListener('click', async function() {
  // 分组：按 dupGroup 聚合整组（含保留项），每组保留第一张（扫描顺序）。
  // Go 侧已为保留项也写入 dupGroup，只按 isDuplicate 分组会漏掉保留项，
  // 导致每组残留一张重复文件。
  const groups = {};
  photoItems.forEach(it => {
    if (it.dupGroup > 0) (groups[it.dupGroup] = groups[it.dupGroup] || []).push(it);
  });
  const toDelete = [];
  Object.values(groups).forEach(g => {
    // 优先删明确标为重复的那些；只有它们缺失时才退回“每组保留第一张”，
    // 免得列表被过滤/重排后把保留原件当成重复删掉。
    const dups = g.filter(it => it.isDuplicate);
    (dups.length ? dups : g.slice(1)).forEach(it => toDelete.push(it.path));
  });
  if (toDelete.length === 0) { alert('没有可删除的重复项。'); return; }
  if (!confirm('将把 ' + toDelete.length + ' 张重复照片移入回收站（每组保留第一张），需要时可从回收站还原。确认？')) return;
  let done = [];
  try {
    // Go 返回真正移走的路径：失败的项（占用、只读、回收站不可用）要留在灯箱里，
    // 否则界面显示“已移入回收站”，磁盘上其实还在。
    done = JSON.parse(await window.deleteDuplicates(JSON.stringify(toDelete)) || '[]') || [];
  } catch (e) {
    appendLog('删除重复项失败：' + (e && e.message ? e.message : e), 'error');
    return;
  }
  appendLog('已把 ' + done.length + ' 张重复照片移入回收站', 'success');
  if (done.length < toDelete.length) {
    appendLog((toDelete.length - done.length) + ' 张未能移入回收站（可能被占用、只读或回收站不可用），已保留在列表中', 'warn');
  }
  photoItems = photoItems.filter(it => !done.includes(it.path));
  // 只清除已删除项的选择，保留其余勾选（用户可能已精心勾选了一批照片）。
  done.forEach(p => { delete photoSelection[p]; });
  // 保持当前页第一张仍可见，避免删除后跳到不存在的页。
  const keepFirst = photoPage * pageSize;
  photoPage = Math.floor(keepFirst / pageSize);
  renderPhotoGrid();
});

// 大图预览：灯箱里看一张放大的印样。
// Go 侧要按原图重采样，通常要几百毫秒，所以先开灯箱显示"载入中"。
// previewToken 用来作废上一次的轮询：连点两张时，先返回的旧图不能盖掉新图。
let previewToken = 0;

function previewPhoto(it) {
  const token = ++previewToken;
  const overlay = document.getElementById('previewOverlay');
  const img = document.getElementById('previewImg');
  const status = document.getElementById('previewStatus');
  document.getElementById('previewName').textContent = it.name;
  img.removeAttribute('src');
  status.textContent = '载入中…';
  status.classList.remove('idle');
  overlay.classList.remove('hidden');

  let tries = 0;
  const tick = async () => {
    if (token !== previewToken) return;
    let url = '';
    try { url = (await window.getLargeThumb(it.path)) || ''; } catch (e) { url = ''; }
    if (token !== previewToken) return; // 期间又打开了别的照片
    if (url) {
      img.src = url;
      status.classList.add('idle');
    } else if (tries++ < 40) {
      setTimeout(tick, 250);
    } else {
      status.textContent = '没有可用的预览';
    }
  };
  tick();
}
document.getElementById('btnPreviewClose').addEventListener('click', () => {
  previewToken++;
  document.getElementById('previewOverlay').classList.add('hidden');
});
document.getElementById('previewOverlay').addEventListener('click', e => {
  if (e.target.id !== 'previewOverlay') return;
  previewToken++;
  document.getElementById('previewOverlay').classList.add('hidden');
});

// ===== 辅助函数（压缩模式） =====
function setSrcPath(path) {
  document.getElementById('srcPath').value = path;
  document.getElementById('srcPath').dataset.paths = JSON.stringify([path]);
}

function appendLog(text, level) {
  level = level || 'info';
  const el = document.getElementById('logView');
  const now = new Date();
  const ts = String(now.getHours()).padStart(2,'0') + ':' + String(now.getMinutes()).padStart(2,'0') + ':' + String(now.getSeconds()).padStart(2,'0');
  const line = document.createElement('div');
  line.className = 'log-line ' + level;
  const time = document.createElement('span');
  time.className = 'log-time';
  time.textContent = '[' + ts + ']';
  line.appendChild(time);
  // 用文本节点渲染日志内容，避免路径中的 < > & 等字符被当作 HTML 解析。
  String(text).split('\n').forEach((part, i) => {
    if (i > 0) line.appendChild(document.createElement('br'));
    line.appendChild(document.createTextNode(part));
  });
  el.appendChild(line);
  el.scrollTop = el.scrollHeight;
}

function setProgress(pct, text) {
  document.getElementById('progressFill').style.width = pct + '%';
  document.getElementById('progressText').textContent = text;
}

// ===== 收集配置 =====
// 把 yyyy-MM-dd 日期输入转换为 Go time.Time 可反序列化的 RFC3339 字符串。
function isoOrNull(value, offsetMs) {
  if (!value) return null;
  const d = new Date(value + 'T00:00:00');
  if (isNaN(d.getTime())) return null;
  return new Date(d.getTime() + (offsetMs || 0)).toISOString();
}

// MB 输入 → 字节；空、非法、非正数一律按 0（不限）处理。
function mbToBytes(id) {
  const v = parseFloat(document.getElementById(id).value);
  if (isNaN(v) || v <= 0) return 0;
  return Math.round(v * 1024 * 1024);
}

// 大小上下限按类型各自校验：填反了在前端就提示，不等到 Go 侧再弹错。
function sizeRangeError(cfg) {
  const rows = [
    ['图片', cfg.imageMinSize, cfg.imageMaxSize],
    ['RAW', cfg.rawMinSize, cfg.rawMaxSize],
    ['视频', cfg.videoMinSize, cfg.videoMaxSize],
    ['音频', cfg.audioMinSize, cfg.audioMaxSize],
  ];
  for (const [name, lo, hi] of rows) {
    if (hi > 0 && lo > hi) return name + '的最小文件大小不能大于最大文件大小';
  }
  return '';
}

function collectConfig() {
  const enabledExts = {};
  const customKind = {};
  const ffmpegOk = ffmpegAvailable();
  // 缺 ffmpeg 时视频/音频不该入队：界面上它们已置灰，若仍按勾选态提交，
  // 整批文件会在运行时逐个报“未找到 ffmpeg”，最后以失败收场。
  const skipKind = kind => !ffmpegOk && (kind === 'video' || kind === 'audio');
  document.querySelectorAll('.ext-box input:checked').forEach(cb => {
    if (skipKind(cb.dataset.kind)) return;
    enabledExts[cb.dataset.ext] = true;
  });
  document.querySelectorAll('.ext-custom-input').forEach(inp => {
    const kind = inp.dataset.kind;
    if (skipKind(kind)) return;
    inp.value.split(',').forEach(e => {
      e = e.trim().toLowerCase();
      if (e && !e.startsWith('.')) e = '.' + e;
      if (e) { enabledExts[e] = true; customKind[e] = kind; }
    });
  });

  const excludePresets = [];
  if (document.getElementById('chkExcludeArchive').checked) excludePresets.push('archive');
  if (document.getElementById('chkExcludeCache').checked) excludePresets.push('cache');

  const excludePatterns = document.getElementById('excludeRules').value
    .split(/[;\n\r]/).map(s => s.trim()).filter(s => s);

  const kindOn = kind => !skipKind(kind) && document.getElementById('ext_group_' + kind).querySelectorAll('.ext-box input:checked').length > 0;
  const imgOn = kindOn('image');
  const rawOn = kindOn('raw');
  const vidOn = kindOn('video');
  const audOn = kindOn('audio');

  const hw = navigator.hardwareConcurrency || 4;
  const workers = Math.max(2, Math.min(8, hw - 2));

  let srcPaths = [];
  try { srcPaths = JSON.parse(document.getElementById('srcPath').dataset.paths || '[]'); } catch(e) {}

  return {
    srcPaths: srcPaths,
    dstPath: document.getElementById('dstPath').value,
    ratio: parseInt(document.getElementById('ratioSlider').value) / 100,
    quality: parseInt(document.getElementById('qualitySlider').value),
    maxDim: parseInt(document.getElementById('maxSlider').value),
    recursive: document.getElementById('chkRecursive').checked,
    overwrite: document.getElementById('chkOverwrite').checked,
    preserveStructure: document.getElementById('chkPreserveStructure').checked,
    outputToSource: document.getElementById('chkOutputToSource').checked,
    workers: workers,
    enableImage: imgOn,
    enableRaw: rawOn,
    enableVideo: vidOn,
    enableAudio: audOn,
    enabledExts: enabledExts,
    customKind: customKind,
    imageMinSize: mbToBytes('imgMinSize'),
    imageMaxSize: mbToBytes('imgMaxSize'),
    rawMinSize: mbToBytes('rawMinSize'),
    rawMaxSize: mbToBytes('rawMaxSize'),
    videoMinSize: mbToBytes('vidMinSize'),
    videoMaxSize: mbToBytes('vidMaxSize'),
    audioMinSize: mbToBytes('audMinSize'),
    audioMaxSize: mbToBytes('audMaxSize'),
    // Go 侧字段是 time.Time：必须传 RFC3339 字符串或 null，传数字会直接反序列化失败。
    // 日期输入按本地时间解析；截止时间加一天以包含所选日期的整天。
    modifiedAfter: isoOrNull(document.getElementById('dateFrom').value, 0),
    modifiedBefore: isoOrNull(document.getElementById('dateTo').value, 86400000),
    namePattern: document.getElementById('namePattern').value.trim(),
    excludePresets: excludePresets,
    excludePatterns: excludePatterns,
    videoCRF: parseInt(document.getElementById('crfSlider').value),
    videoAudioCopy: document.getElementById('chkAudioCopy').checked,
    audioFormat: document.getElementById('audioFormat').value,
    audioBitrate: parseInt(document.getElementById('audioBitrate').value),
    imageFormat: document.getElementById('imageFormat').value,
    ffmpegPath: document.getElementById('tool_ffmpeg').value.trim(),
    ffprobePath: document.getElementById('tool_ffprobe').value.trim(),
    dcrawPath: document.getElementById('tool_dcraw').value.trim(),
    magickPath: document.getElementById('tool_magick').value.trim(),
  };
}

// ===== 设置持久化 =====
window.buildSettingsIni = function() {
  const lines = [];
  const kv = (k, v) => lines.push(k + '=' + v);
  const checked = id => document.getElementById(id).checked ? '1' : '0';

  kv('ratio_pct', document.getElementById('ratioSlider').value);
  kv('quality', document.getElementById('qualitySlider').value);
  kv('max', document.getElementById('maxSlider').value);
  kv('video_crf', document.getElementById('crfSlider').value);
  kv('recursive', checked('chkRecursive'));
  kv('overwrite', checked('chkOverwrite'));
  kv('preserve_structure', checked('chkPreserveStructure'));
  kv('output_to_source', checked('chkOutputToSource'));
  kv('audio_copy', checked('chkAudioCopy'));
  kv('exclude_archive', checked('chkExcludeArchive'));
  kv('exclude_cache', checked('chkExcludeCache'));
  // 文件大小按类型各存一组；旧版的 filter_min_mb / filter_max_mb 只读不写（见 Go 侧迁移）。
  [['image', 'img'], ['raw', 'raw'], ['video', 'vid'], ['audio', 'aud']].forEach(([kind, prefix]) => {
    kv('filter_' + kind + '_min_mb', document.getElementById(prefix + 'MinSize').value || '0');
    kv('filter_' + kind + '_max_mb', document.getElementById(prefix + 'MaxSize').value || '0');
  });
  kv('filter_name', document.getElementById('namePattern').value);
  kv('filter_date_from', document.getElementById('dateFrom').value);
  kv('filter_date_to', document.getElementById('dateTo').value);
  kv('exclude_rules', document.getElementById('excludeRules').value);
  kv('image_format', document.getElementById('imageFormat').value);
  kv('audio_format', document.getElementById('audioFormat').value);
  kv('audio_bitrate', document.getElementById('audioBitrate').value);

  ['image', 'raw', 'video', 'audio'].forEach(kind => {
    const g = document.getElementById('ext_group_' + kind);
    const parts = [];
    g.querySelectorAll('.ext-box input').forEach(cb => {
      parts.push(cb.dataset.ext + '=' + (cb.checked ? '1' : '0'));
    });
    kv('exts_' + kind, 'v2:' + parts.join(','));
    kv('enable_' + kind, g.querySelectorAll('.ext-box input:checked').length > 0 ? '1' : '0');
    const custom = g.querySelector('.ext-custom-input');
    if (custom) kv('custom_' + kind, custom.value);
  });

  ['ffmpeg', 'ffprobe', 'dcraw', 'magick'].forEach(key => {
    const el = document.getElementById('tool_' + key);
    const auto = el.dataset.auto === '1';
    kv(key, auto ? '' : el.value);
  });

  const srcEl = document.getElementById('srcPath');
  const paths = [];
  try { paths.push(...JSON.parse(srcEl.dataset.paths || '[]')); } catch (e) {}
  // 用制表符分隔：ini 按行解析，换行会导致后续路径全部丢失。
  kv('sources', paths.join('\t'));
  kv('dst', document.getElementById('dstPath').value);

  // 整理模式设置（输出目录与压缩模式共用 dst，不再单独存一份）
  kv('sorter_src', document.getElementById('sorterSrc').value);
  kv('sorter_datefmt', document.getElementById('sorterDateFmt').value.trim() || '{yyyy}-{mm}');
  kv('sorter_bytype', checked('sorterByType'));
  kv('sorter_copy', checked('sorterCopy'));
  kv('sorter_recursive', checked('sorterRecursive'));
  return lines.join('\n');
};

// ===== 初始化 =====
// 只初始化一次：即使将来注入时机变化导致 appInit 被再次触发也不会重复设置。
if (!window.__archivePrepInitialized) {
  window.__archivePrepInitialized = true;
  window.appInit();
}