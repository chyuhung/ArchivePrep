// ===== 模式切换 =====
let currentMode = 'sorter';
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
}
document.getElementById('modeBtnSorter').addEventListener('click', () => switchMode('sorter'));
document.getElementById('modeBtnCompress').addEventListener('click', () => switchMode('compress'));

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
  // 整理模式的源也同步（拖入的是文件夹时）
  const dirs = paths.filter(p => !/\.[a-z0-9]{2,5}$/i.test(p));
  if (dirs.length > 0) document.getElementById('sorterSrc').value = dirs[0];
});

// ===== 按钮绑定（压缩模式） =====
document.getElementById('btnBrowseSrcDir').addEventListener('click', () => {
  const p = window.browseSrcDir();
  if (p) setSrcPath(p);
});
document.getElementById('btnBrowseSrcFile').addEventListener('click', () => {
  const p = window.browseSrcFile();
  if (p) setSrcPath(p);
});
document.getElementById('btnBrowseDst').addEventListener('click', () => {
  const p = window.browseDst();
  if (p) document.getElementById('dstPath').value = p;
});
document.getElementById('btnClearSrc').addEventListener('click', () => window.clearSrc());
document.getElementById('btnReDetect').addEventListener('click', () => window.reDetect());
document.getElementById('btnCopyLog').addEventListener('click', () => {
  navigator.clipboard.writeText(document.getElementById('logView').textContent);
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
  window.startWithConfig(JSON.stringify(cfg));
});

document.getElementById('linkFfmpeg').addEventListener('click', e => { e.preventDefault(); window.openUrl('https://www.gyan.dev/ffmpeg/builds/'); });
document.getElementById('linkMagick').addEventListener('click', e => { e.preventDefault(); window.openUrl('https://imagemagick.org/download/'); });
document.getElementById('linkDcraw').addEventListener('click', e => { e.preventDefault(); window.openUrl('https://github.com/ncruces/dcraw/releases'); });

// ===== 整理模式 =====
const PAGE_SIZE = 24;
let photoItems = [];        // 全部扫描结果
let photoSelection = {};    // path -> true
let photoPage = 0;
let photoAnchor = -1;       // Shift 范围选择锚点

document.getElementById('btnSorterBrowse').addEventListener('click', () => {
  // 复用文件夹选择：借道压缩的浏览（Go 绑定），取目录
  const p = window.browseSrcDir();
  if (p) document.getElementById('sorterSrc').value = p;
});

document.getElementById('btnScan').addEventListener('click', () => {
  const src = document.getElementById('sorterSrc').value.trim();
  if (!src) { alert('请先选择要整理的源文件夹（点“浏览…”或拖入窗口）。'); return; }
  const recursive = document.getElementById('sorterRecursive').checked;
  appendLog('正在扫描：' + src, 'info');
  setProgress(0, '扫描中…');
  const items = JSON.parse(window.scanPhotos(src, recursive));
  photoItems = items;
  photoSelection = {};
  items.forEach(it => { if (!it.isDuplicate) photoSelection[it.path] = true; });
  photoPage = 0;
  photoAnchor = -1;
  renderPhotoGrid();
  const dupCount = items.filter(i => i.isDuplicate).length;
  const noDate = items.filter(i => !i.date).length;
  appendLog('扫描完成：共 ' + items.length + ' 张（重复 ' + dupCount + '，无有效日期 ' + noDate + '）', 'success');
  setProgress(100, '共 ' + items.length + ' 张');
});

function renderPhotoGrid() {
  const grid = document.getElementById('photoGrid');
  grid.classList.toggle('empty', photoItems.length === 0);
  grid.innerHTML = '';
  const start = photoPage * PAGE_SIZE;
  const pageItems = photoItems.slice(start, start + PAGE_SIZE);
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
  const tick = () => {
    const url = window.getThumb(path);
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

function updatePageLabel() {
  const pages = Math.max(1, Math.ceil(photoItems.length / PAGE_SIZE));
  document.getElementById('pageLabel').textContent = '第 ' + (photoPage + 1) + '/' + pages + ' 页 · 已选 ' + Object.keys(photoSelection).length + ' 张';
}

document.getElementById('btnPrevPage').addEventListener('click', () => { if (photoPage > 0) { photoPage--; renderPhotoGrid(); } });
document.getElementById('btnNextPage').addEventListener('click', () => {
  const pages = Math.max(1, Math.ceil(photoItems.length / PAGE_SIZE));
  if (photoPage < pages - 1) { photoPage++; renderPhotoGrid(); }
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
    dateFmt: document.getElementById('sorterDateFmt').value,
    byType: document.getElementById('sorterByType').checked,
    copy: document.getElementById('sorterCopy').checked,
    paths: paths
  };
  appendLog('开始整理 ' + paths.length + ' 张到 ' + dest, 'info');
  setProgress(0, '整理中…');
  // 按钮状态由 Go 在参数校验通过后设置，避免校验失败时按钮永久停在“整理中…”。
  window.organizePhotos(JSON.stringify(cfg));
});

// 整理完成/失败回调：Go 侧返回本次成功移动的路径；复制模式下源文件仍在，保留列表。
window.onOrganizeDone = function(movedPaths, copyMode) {
  if (Array.isArray(movedPaths) && movedPaths.length > 0 && !copyMode) {
    const gone = new Set(movedPaths);
    photoItems = photoItems.filter(it => !gone.has(it.path));
    gone.forEach(p => { delete photoSelection[p]; });
  }
  const pages = Math.max(1, Math.ceil(photoItems.length / PAGE_SIZE));
  if (photoPage >= pages) photoPage = pages - 1;
  renderPhotoGrid();
  document.getElementById('btnOrganizeText').textContent = '开始整理';
  document.getElementById('btnOrganize').dataset.running = 'false';
};

document.getElementById('btnDeleteDup').addEventListener('click', function() {
  // 分组：按 dupGroup 聚合整组（含保留项），每组保留第一张（扫描顺序）。
  // Go 侧已为保留项也写入 dupGroup，只按 isDuplicate 分组会漏掉保留项，
  // 导致每组残留一张重复文件。
  const groups = {};
  photoItems.forEach(it => {
    if (it.dupGroup > 0) (groups[it.dupGroup] = groups[it.dupGroup] || []).push(it);
  });
  const toDelete = [];
  Object.values(groups).forEach(g => g.slice(1).forEach(it => toDelete.push(it.path)));
  if (toDelete.length === 0) { alert('没有可删除的重复项。'); return; }
  if (!confirm('将删除 ' + toDelete.length + ' 张重复照片（每组保留第一张），不可恢复。确认？')) return;
  const n = window.deleteDuplicates(JSON.stringify(toDelete));
  appendLog('已删除 ' + n + ' 张重复照片', 'success');
  photoItems = photoItems.filter(it => !toDelete.includes(it.path));
  photoSelection = {};
  renderPhotoGrid();
});

// 大图预览
function previewPhoto(it) {
  const overlay = document.getElementById('previewOverlay');
  document.getElementById('previewName').textContent = it.name;
  const img = document.getElementById('previewImg');
  let tries = 0;
  const tick = () => {
    const url = window.getLargeThumb(it.path);
    if (url) { img.src = url; overlay.classList.remove('hidden'); }
    else if (tries++ < 20) setTimeout(tick, 300);
  };
  tick();
}
document.getElementById('btnPreviewClose').addEventListener('click', () => {
  document.getElementById('previewOverlay').classList.add('hidden');
});
document.getElementById('previewOverlay').addEventListener('click', e => {
  if (e.target.id === 'previewOverlay') document.getElementById('previewOverlay').classList.add('hidden');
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
    minSize: parseFloat(document.getElementById('minSize').value) * 1024 * 1024 || 0,
    maxSize: parseFloat(document.getElementById('maxSize').value) * 1024 * 1024 || 0,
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
  kv('filter_min_mb', document.getElementById('minSize').value || '0');
  kv('filter_max_mb', document.getElementById('maxSize').value || '0');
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
  kv('sorter_datefmt', document.getElementById('sorterDateFmt').value);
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