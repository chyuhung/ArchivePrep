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

// ===== 二次确认框 =====
// 全程序只走这一处「确定 / 取消」。原生 confirm/alert 是 WebView 自己的灰框，
// 和登记册的纸墨对不上，按钮文字也没法按场景写清楚（“移入回收站” / “开始复制”）。
const dlgOverlay = document.getElementById('dialogOverlay');
const dlgTitle = document.getElementById('dialogTitle');
const dlgBody = document.getElementById('dialogBody');
const dlgOk = document.getElementById('dialogOk');
const dlgCancel = document.getElementById('dialogCancel');
let dialogResolve = null;

function dialogOpen() {
  return !!(dlgOverlay && !dlgOverlay.classList.contains('hidden'));
}

// uiConfirm 返回 Promise<boolean>：确认 true，取消/Esc/点遮罩 false。
function uiConfirm(opts) {
  opts = opts || {};
  return new Promise(resolve => {
    // 已经有一个开着（例如连点两次开始）：先把旧的按取消收掉，别让它的 await 永远挂着。
    if (dialogResolve) closeDialog(false);
    dialogResolve = resolve;
    dlgTitle.textContent = opts.title || '确认';
    dlgBody.textContent = opts.message || '';
    dlgBody.classList.toggle('mono', !!opts.mono);
    dlgBody.scrollTop = 0;
    dlgOk.textContent = opts.okText || '确定';
    dlgCancel.hidden = opts.cancel === false;
    dlgCancel.textContent = opts.cancelText || '取消';
    dlgOverlay.classList.remove('hidden');
    dlgOk.focus();
  });
}

function closeDialog(ok) {
  if (!dialogResolve) return;
  const resolve = dialogResolve;
  dialogResolve = null;
  dlgOverlay.classList.add('hidden');
  resolve(!!ok);
}

// 只有「知道了」一个按钮的提示框。
function uiAlert(message, title) {
  return uiConfirm({ title: title || '提示', message: message, okText: '知道了', cancel: false });
}
// Go 侧参数校验失败等场景直接调它（见 webview.go），保持和前端同一个框。
window.uiError = function (message) { return uiAlert(message, '出错了'); };

dlgOk.addEventListener('click', () => closeDialog(true));
dlgCancel.addEventListener('click', () => closeDialog(false));
dlgOverlay.addEventListener('click', e => {
  if (e.target === dlgOverlay) closeDialog(false);
});
// 对话框的键盘在捕获阶段处理：先于菜单、灯箱、全局快捷键，
// 否则一次 Esc 会同时关掉对话框和它背后的东西。
document.addEventListener('keydown', e => {
  if (!dialogOpen()) return;
  if (e.key === 'Escape') {
    e.preventDefault(); e.stopImmediatePropagation(); closeDialog(false); return;
  }
  if (e.key === 'Enter') {
    e.preventDefault(); e.stopImmediatePropagation();
    // 焦点在「取消」上时回车应当取消——按钮语义比“回车=确定”优先。
    closeDialog(document.activeElement !== dlgCancel);
  }
}, true);

// 灯箱是两种模式共用的同一个模块，但两份数据各存各的：
// 整理模式是扫出来的照片表，压缩模式是「本次会处理的图片」。
// 切换模式时把当前这份存起来、把另一份装回来，网格本身不用重画两套。
const gridState = {
  sorter:   { items: [], selection: {}, page: 0, anchor: -1, lastSrc: '' },
  compress: { items: [], selection: {}, page: 0, anchor: -1, lastSrc: '' }
};

function saveGridState() {
  gridState[currentMode] = {
    items: photoItems,
    selection: photoSelection,
    page: photoPage,
    anchor: photoAnchor,
    lastSrc: lastScannedSrc
  };
}

function loadGridState(mode) {
  const st = gridState[mode] || gridState.sorter;
  photoItems = st.items;
  photoSelection = st.selection;
  photoPage = st.page;
  photoAnchor = st.anchor;
  lastScannedSrc = st.lastSrc;
}

function switchMode(mode) {
  if (mode !== currentMode) {
    saveGridState();
    currentMode = mode;
    loadGridState(mode);
  }
  hideMenu();   // 模式按钮现在和菜单同一行，点它要先把展开的菜单收掉
  closeParams();   // 参数浮层只属于压缩模式，切走就收
  document.getElementById('app').dataset.mode = mode;
  document.getElementById('modeBtnSorter').classList.toggle('active', mode === 'sorter');
  document.getElementById('modeBtnCompress').classList.toggle('active', mode === 'compress');
  document.getElementById('modeBtnSorter').setAttribute('aria-pressed', mode === 'sorter' ? 'true' : 'false');
  document.getElementById('modeBtnCompress').setAttribute('aria-pressed', mode === 'compress' ? 'true' : 'false');
  // 主操作按钮统一在底部操作栏，按模式切换显示
  document.getElementById('btnStart').classList.toggle('hidden', mode !== 'compress');
  document.getElementById('btnQueue').classList.toggle('hidden', mode !== 'compress');
  document.getElementById('btnOrganize').classList.toggle('hidden', mode !== 'sorter');
  applyModeAvailability();
  syncDstAvailability();
  updateCompressScanBtn();
  placeToasts();   // 两种模式的底沿高度不同，提示条要跟着换位置
  // 灯箱换了一份数据：重画并按新尺寸重排。
  renderPhotoGrid();
  syncEmptyState();
  requestAnimationFrame(() => relayoutGrid());
  // 进压缩模式一律重列清单：源可能在整理模式下被换过（拖放、Go 侧回填），
  // 沿用旧清单会让人对着灯箱以为"就这些"，实际开跑是另一批。
  if (mode === 'compress') scheduleCompressScan(60);
  scheduleSave();
}

// 压缩专用控件：整理模式下整块收起（压缩登记条）或置灰且真正 disabled。
// 输入与输出按模式各有一套：压缩用「压缩源 / 压缩输出」，整理用「整理源 / 整理输出」，
// 互不影响，因此这里不需要任何“共用”说明。
const COMPRESS_ONLY_IDS = [
  'srcPath', 'btnBrowseSrcDir', 'btnBrowseSrcFile', 'btnClearSrc',
  'compressDst', 'btnBrowseCompressDst',
  'chkOutputToSource', 'chkPreserveStructure', 'chkRecursive', 'chkOverwrite'
];

function applyModeAvailability() {
  const off = currentMode !== 'compress';
  COMPRESS_ONLY_IDS.forEach(id => {
    const el = document.getElementById(id);
    if (el) el.disabled = off;
  });
}

// 「输出到源文件夹」勾上后，压缩输出目录完全不参与本次压缩。留着一个可改的
// 输入框只会让人以为结果会写进去——这里直接禁用，并用角标说明“本次不使用”。
// 整理输出是另一套输入框，不受这个勾选影响。
function syncDstAvailability() {
  const dst = document.getElementById('compressDst');
  const browse = document.getElementById('btnBrowseCompressDst');
  const note = document.getElementById('dstMutedNote');
  const toSource = document.getElementById('chkOutputToSource');
  const muted = currentMode === 'compress' && !!(toSource && toSource.checked);
  dst.disabled = muted;
  if (browse) browse.disabled = muted;
  if (note) note.hidden = !muted;
  dst.title = muted ? '已勾选「输出到源文件夹」，压缩结果写在源文件旁边，此目录不参与本次压缩' : '';
}
document.getElementById('modeBtnSorter').addEventListener('click', () => switchMode('sorter'));
document.getElementById('modeBtnCompress').addEventListener('click', () => switchMode('compress'));
document.getElementById('chkOutputToSource').addEventListener('change', syncDstAvailability);
applyModeAvailability();
syncDstAvailability();

// 窗口尺寸变化：灯箱能放的格数变了就重排（防抖，避免拖动窗口时反复重画）
let gridResizeTimer = 0;
let gridSettleTimer = 0;
window.addEventListener('resize', () => {
  clearTimeout(gridResizeTimer);
  gridResizeTimer = setTimeout(() => {
    const next = measureGrid();
    if (next && next !== pageSize) relayoutGrid();
  }, 160);
});

// ===== 灯箱开关 =====
// 灯箱 = 缩略图网格那一整块，两种模式共用、默认常驻。
// 开关管的是「这块区域显示不显示」，不是「能不能看大图」——
// 大图查看（双击 / Ctrl+P）始终可用，灯箱收起时只是没有网格可点。
function lightboxEnabled() {
  const el = document.getElementById('chkLightbox');
  return !el || el.checked;
}

function syncLightboxUI() {
  const on = lightboxEnabled();
  document.getElementById('app').dataset.lightbox = on ? 'on' : 'off';
  // 收起后再展开，灯箱尺寸变了，网格要按新尺寸重排。
  if (on) requestAnimationFrame(() => relayoutGrid());
}

// Go 侧恢复设置时调用（见 webview.go 的 lightbox 键）。
window.setLightbox = function (on) {
  const el = document.getElementById('chkLightbox');
  if (el) el.checked = !!on;
  syncLightboxUI();
};

// 压缩页的「扫描」按钮：有源才可点。清单走的是和真正开跑同一条筛选规则
// （Go 侧 previewCompressSources），所以灯箱里看到的就是会被处理的那批。
function updateCompressScanBtn() {
  const btn = document.getElementById('btnScanCompress');
  if (!btn) return;
  const src = document.getElementById('srcPath').value.trim();
  btn.disabled = !src;
  btn.title = src
    ? '按当前筛选条件重新列出本次会处理的图片（F5）'
    : '先选择压缩源';
}

// Go 侧写入源路径后回调：按钮可用状态与设置都得跟着变。
window.onSourcesChanged = function () {
  updateCompressScanBtn();
  scheduleCompressScan(120);
  scheduleSave();
};

// 压缩灯箱的清单：源或筛选条件一变就重列。
// 防抖是必须的——拖日期框、勾扩展名都会连续触发，而每次都要扫一遍目录。
let compressListMeta = null;
let compressListError = '';
let compressScanTimer = 0;
let compressScanToken = 0;
function scheduleCompressScan(delay) {
  clearTimeout(compressScanTimer);
  compressScanTimer = setTimeout(refreshCompressList, delay === undefined ? 450 : delay);
}

async function refreshCompressList() {
  // 清单只属于压缩模式。整理模式下触发重扫会把整理扫出来的照片表冲掉，
  // 所以直接不跑；切回压缩模式时 switchMode 会自己补一次扫描。
  if (currentMode !== 'compress') return;
  const src = document.getElementById('srcPath').value.trim();
  const token = ++compressScanToken;
  if (!src) {
    applyCompressItems([], null);
    return;
  }
  const grid = document.getElementById('photoGrid');
  if (grid) grid.classList.add('loading');
  let res = null;
  try {
    const raw = await window.previewCompressSources(JSON.stringify(collectConfig()));
    res = raw ? JSON.parse(raw) : null;
  } catch (e) {
    res = null;
  }
  if (token !== compressScanToken) return;   // 期间又改了条件，这次结果作废
  if (grid) grid.classList.remove('loading');
  applyCompressItems((res && res.items) || [], res);
}

function applyCompressItems(items, res) {
  compressListMeta = res;
  compressListError = (res && res.error) || '';
  photoItems = items;
  photoSelection = {};
  items.forEach(it => { photoSelection[it.path] = true; });
  photoPage = 0;
  photoAnchor = -1;
  lastViewedPath = '';
  saveGridState();
  if (currentMode === 'compress') {
    renderPhotoGrid();
    syncEmptyState();
  }
}

// 打开大图：整理与压缩走同一个入口，灯箱里看到的就是当前这份清单。
function openPreviewFromMenu() {
  if (!photoItems.length) {
    uiAlert(currentMode === 'sorter'
      ? '灯箱还是空的：先选整理源并扫描照片。'
      : '灯箱还是空的：先选压缩源，灯箱会列出本次会处理的图片。', '没有可查看的照片');
    return;
  }
  const firstPicked = Object.keys(photoSelection)[0];
  const it = (firstPicked && photoItems.find(x => x.path === firstPicked)) || photoItems[0];
  openLightboxPreview(it);
}

document.getElementById('btnScanCompress').addEventListener('click', () => scheduleCompressScan(0));
document.getElementById('chkLightbox').addEventListener('change', () => {
  syncLightboxUI();
  scheduleSave();
});

// ===== 压缩筛选条件 → 灯箱清单 =====
// 灯箱列的是「本次会处理的图片」，所以凡是会影响筛选结果的控件，一变就得重列。
// 参数侧栏里只有筛选这一半会改清单；缩放/质量这类只改输出，不动清单，不必重扫。
const COMPRESS_FILTER_IDS = [
  'chkRecursive', 'chkExcludeArchive', 'chkExcludeCache',
  'imgMinSize', 'vidMinSize', 'dateFrom', 'dateTo', 'namePattern', 'excludeRules'
];
COMPRESS_FILTER_IDS.forEach(id => {
  const el = document.getElementById(id);
  if (!el) return;
  const ev = el.type === 'checkbox' ? 'change' : 'input';
  el.addEventListener(ev, () => scheduleCompressScan());
});
// 媒体类型是动态生成的勾选框，监听挂在容器上（见下方 extGroups 生成之后）。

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
// 缩放比例按长宽算，不是按面积：50% 会让面积只剩 1/4。
// 直接在标尺右侧把它换算成面积写出来，省得按“体积减半”来预期。
const ratioSliderEl = document.getElementById('ratioSlider');
function paintRatio() {
  const v = parseInt(ratioSliderEl.value, 10) || 0;
  document.getElementById('ratioVal').textContent = v + '%';
  const area = Math.round(v * v / 100);
  document.getElementById('ratioHint').textContent = v >= 100
    ? '保持原始尺寸，只按「JPEG 质量」压缩'
    : '长宽各缩 ' + v + '% → 面积 ' + area + '%，体积接近此值';
  paintSlider(ratioSliderEl);
}
ratioSliderEl.addEventListener('input', paintRatio);
paintRatio();
bindSlider('qualitySlider', 'qualityVal', '');
bindSlider('crfSlider', 'crfVal', '');
document.getElementById('maxSlider').addEventListener('input', e => {
  const v = parseInt(e.target.value);
  document.getElementById('maxVal').textContent = v <= 0 ? '不限制' : v + ' px';
  paintSlider(e.target);
});
paintSlider(document.getElementById('maxSlider'));

// 视频最长边与图片分开：以前沿用图片的 maxDim，界面写在「图片」组里，
// 实际却会缩放视频，属于明确的语义错位。
const videoMaxEl = document.getElementById('videoMaxSlider');
function paintVideoMax() {
  const v = parseInt(videoMaxEl.value, 10) || 0;
  document.getElementById('videoMaxVal').textContent = v <= 0 ? '不限制' : v + ' px';
  paintSlider(videoMaxEl);
}
videoMaxEl.addEventListener('input', () => { paintVideoMax(); clearPresetActive(); });
paintVideoMax();

// ===== 压缩预设 =====
// 绝大多数人不想研究 ratio / quality / maxDim 的组合；给四档常用值，
// 点一下就把三根滑块调好。手动拖动任意滑块后取消高亮（说明已偏离预设）。
const PRESETS = {
  extreme:  { ratio: 40, quality: 72, max: 1920 },
  standard: { ratio: 60, quality: 85, max: 0 },
  high:     { ratio: 80, quality: 92, max: 0 },
  resize:   { ratio: 100, quality: 88, max: 0 }
};
const presetChips = document.querySelectorAll('.preset-chip');
function clearPresetActive() {
  presetChips.forEach(c => c.classList.remove('active'));
}
function applyPreset(name) {
  const p = PRESETS[name];
  if (!p) return;
  document.getElementById('ratioSlider').value = p.ratio;
  document.getElementById('qualitySlider').value = p.quality;
  document.getElementById('maxSlider').value = p.max;
  // 触发各滑块的 input 监听，把数值标签、面积提示、进度填充一起刷新。
  ['ratioSlider', 'qualitySlider', 'maxSlider'].forEach(id => {
    document.getElementById(id).dispatchEvent(new Event('input', { bubbles: true }));
  });
  presetChips.forEach(c => c.classList.toggle('active', c.dataset.preset === name));
}
presetChips.forEach(chip => {
  chip.addEventListener('click', () => applyPreset(chip.dataset.preset));
});
['ratioSlider', 'qualitySlider', 'maxSlider', 'videoMaxSlider'].forEach(id => {
  document.getElementById(id).addEventListener('input', clearPresetActive);
});


// ===== 媒体类型复选框 =====
const extConfig = [
  { kind: 'image', title: '图片', exts: [
    {key:'.jpg', label:'jpg/jpeg'}, {key:'.png', label:'png'},
    {key:'.heic', label:'heic'}, {key:'.avif', label:'avif'}
  ]},
  { kind: 'raw', title: 'RAW', exts: [
    {key:'.arw', label:'arw/sr2'}, {key:'.cr2', label:'cr2/cr3'}, {key:'.nef', label:'nef/nrw'},
    {key:'.dng', label:'dng/raw'}, {key:'.raf', label:'raf'}, {key:'.orf', label:'orf'},
    {key:'.rw2', label:'rw2/rwz'}, {key:'.pef', label:'pef/ptx'}
  ]},
  { kind: 'video', title: '视频', exts: [
    {key:'.mp4', label:'mp4/m4v'}, {key:'.mov', label:'mov'}, {key:'.mkv', label:'mkv'},
    {key:'.webm', label:'webm'}, {key:'.avi', label:'avi'}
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
  extGroupsEl.appendChild(div);
});
// 勾选媒体类型会改变「本次会处理的图片」，灯箱清单要跟着重列。
extGroupsEl.addEventListener('change', () => scheduleCompressScan());

// ===== 分组状态与上下文置灰 =====
window.applyExtState = function(kind, ext, checked) {
  document.querySelectorAll('.ext-box input[data-ext="' + ext + '"]').forEach(cb => { cb.checked = checked; });
  refreshExtGroups();
};

window.refreshExtGroups = function() {
  ['image', 'raw', 'video'].forEach(kind => {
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
// “界面说本次跳过、实际仍把视频提交上去”的情况。
function ffmpegAvailable() {
  const el = document.getElementById('tool_ffmpeg');
  const st = document.getElementById('status_ffmpeg');
  return !!(el && el.value.trim() !== '' && st && st.className.includes('ok'));
}

// RAW 的输出格式是固定的 jpg：选了 png 只影响位图，RAW 不会跟着变。
// 选中 RAW 且格式不是 jpg 时，在格式行旁挂一句提醒，别让人以为 RAW 也转了。
function syncRawFmtNote() {
  const note = document.getElementById('rawFmtNote');
  if (!note) return;
  const fmt = document.getElementById('imageFormat').value;
  const g = document.getElementById('ext_group_raw');
  const rawOn = !!(g && g.querySelectorAll('.ext-box input:checked').length > 0);
  note.hidden = !(rawOn && fmt && fmt !== 'jpg');
}

// 元数据选项联动：
//  - 不保留文件时间时，「用拍摄时间校准」没有落点，置灰并禁用；
//  - 输出格式不是 jpg（png）时 EXIF 写不进去，挂一条提示。
function syncMetaOptions() {
  const keepTimes = document.getElementById('chkKeepFileTimes');
  const keepInfo = document.getElementById('chkKeepShootInfo');
  const fix = document.getElementById('chkShootTimeFix');
  const row = fix ? fix.closest('.checkbox') : null;
  const fixable = !!(keepTimes && keepTimes.checked);
  if (fix) fix.disabled = !fixable;
  if (row) row.classList.toggle('disabled', !fixable);

  const note = document.getElementById('metaNote');
  if (!note) return;
  const fmt = document.getElementById('imageFormat').value;
  const g = document.getElementById('ext_group_image');
  const imgOn = !!(g && g.querySelectorAll('.ext-box input:checked').length > 0);
  const show = imgOn && keepInfo && keepInfo.checked && fmt && fmt !== 'jpg';
  note.hidden = !show;
  if (show) {
    // 说清楚是哪一种输出写不了，以及 RAW 不受影响（RAW 恒输出 jpg）。
    note.textContent = fmt + ' 写不了 EXIF：位图会丢拍摄信息，只剩文件时间（RAW 仍输出 jpg），要保留请选 jpg';
  }
}
document.getElementById('chkKeepFileTimes').addEventListener('change', syncMetaOptions);
document.getElementById('chkKeepShootInfo').addEventListener('change', syncMetaOptions);
document.getElementById('imageFormat').addEventListener('change', syncMetaOptions);

window.refreshContext = function() {
  const ffmpegOk = ffmpegAvailable();
  const groupOn = kind => {
    const g = document.getElementById('ext_group_' + kind);
    return !!(g && g.querySelectorAll('.ext-box input:checked').length > 0);
  };
  const videoOn = groupOn('video');
  const videoParams = document.getElementById('param-group-video');
  if (videoParams) videoParams.classList.toggle('disabled', !(videoOn && ffmpegOk));
  const vg = document.getElementById('ext_group_video');
  if (vg) vg.classList.toggle('disabled', !ffmpegOk);
  // 体积门槛跟着类型勾选走：没勾选的类型填了也不会被处理，直接禁掉更直观。
  document.querySelectorAll('.size-row').forEach(row => {
    const kind = row.dataset.kind;
    const picked = kind === 'image'
      ? (groupOn('image') || groupOn('raw')) // 图片门槛同时管 RAW
      : groupOn(kind);
    const usable = picked && (kind === 'image' || ffmpegOk);
    row.classList.toggle('disabled', !usable);
    row.querySelectorAll('input').forEach(inp => { inp.disabled = !usable; });
  });
  // ffmpeg 状态变化会影响“本次”摘要里说的内容，顺手同步一次。
  if (window.updateParamSummary) window.updateParamSummary();
  syncRawFmtNote();
  syncMetaOptions();
};
document.getElementById('imageFormat').addEventListener('change', syncRawFmtNote);
syncMetaOptions();

// 窗口行为：勾选立即生效并落盘（后端只改 settings.ini 的这一行，
// 不重写整份配置，免得把还没恢复完的输入框值一起写进去）。
const chkCloseToTray = document.getElementById('chkCloseToTray');
if (chkCloseToTray) {
  chkCloseToTray.addEventListener('change', () => {
    try {
      const p = window.applyCloseMode(chkCloseToTray.checked);
      if (p && p.catch) p.catch(() => {});
    } catch (e) {}
  });
}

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
    // 勾了视频但 ffmpeg 不可用时，别承诺做不到的事。
    if (on('video') && !ffmpegReady()) {
      parts.push('视频缺 ffmpeg，本次跳过');
    } else {
      if (on('video')) {
        const copy = document.getElementById('chkAudioCopy');
        const vmax = parseInt(val('videoMaxSlider'), 10) || 0;
        parts.push('视频 CRF ' + val('crfSlider') +
          (vmax > 0 ? ' · 最长边 ' + vmax + 'px' : '') +
          (copy && copy.checked ? ' · 音频直拷' : ''));
      }
    }
    // 体积门槛：只说“会跳过什么”，比罗列两个数字更好判断。
    const gates = [];
    const imgMb = parseFloat(val('imgMinSize')) || 0;
    const vidMb = parseFloat(val('vidMinSize')) || 0;
    if ((on('image') || on('raw')) && imgMb > 0) gates.push('图片<' + imgMb + 'MB 跳过');
    if (on('video') && vidMb > 0) gates.push('视频<' + vidMb + 'MB 跳过');
    if (gates.length) parts.push(gates.join('、'));

    // 元数据策略对所有类型生效，单独一段，避免和图片/视频参数混在一起。
    const keepInfo = document.getElementById('chkKeepShootInfo');
    const keepTimes = document.getElementById('chkKeepFileTimes');
    const fix = document.getElementById('chkShootTimeFix');
    const infoOn = !!(keepInfo && keepInfo.checked);
    const timesOn = !!(keepTimes && keepTimes.checked);
    const fixOn = timesOn && !!(fix && fix.checked);
    let metaText;
    if (infoOn && timesOn) metaText = fixOn ? '原始信息 保留（按拍摄时间校准）' : '原始信息 保留';
    else if (infoOn) metaText = '原始信息 仅 EXIF';
    else if (timesOn) metaText = fixOn ? '原始信息 仅文件时间（按拍摄时间校准）' : '原始信息 仅文件时间';
    else metaText = '原始信息 不保留';
    parts.push(metaText);

    const text = parts.length ? parts.join('｜') : '还没有选中任何媒体类型';
    // 摘要常驻在压缩登记条里（一行，溢出省略），悬停看全文。
    const target = document.getElementById('paramSummary') || el;
    target.textContent = text;
    target.title = text;
  };
  // 参数现在收在菜单栏「压缩参数」展开的浮层里（#paramsPop），摘要跟着整块浮层听变化。
  const panel = document.getElementById('paramsPop');
  if (panel) {
    panel.addEventListener('input', window.updateParamSummary);
    panel.addEventListener('change', window.updateParamSummary);
  }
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
    scheduleCompressScan();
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
    <input type="text" class="path-input" id="tool_${t.key}" placeholder="留空自动检测" readonly data-auto="0" title="${t.label} 的完整路径；留空则自动检测">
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
  scheduleSave();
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
document.getElementById('btnBrowseCompressDst').addEventListener('click', async () => {
  const p = await window.browseDst();
  if (p) { document.getElementById('compressDst').value = p; scheduleSave(); }
});
document.getElementById('btnClearSrc').addEventListener('click', async () => {
  await window.clearSrc();
  updateCompressScanBtn();
  scheduleSave();
});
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
  logUnread = 0; logUnreadError = false;
  refreshLogBadge();
});
document.getElementById('btnToggleLog').addEventListener('click', () => {
  const sec = document.querySelector('.log-section');
  sec.classList.toggle('collapsed');
  document.getElementById('logToggleText').textContent = sec.classList.contains('collapsed') ? '展开' : '收起';
  refreshLogBadge();
});
document.getElementById('btnSelectAllFilter').addEventListener('click', () => {
  // 缺 ffmpeg 时视频即使勾上也处理不了（提交时会被剔除），
  // 这里就别勾起来，否则“全选”与实际执行的范围不一致。
  const ffmpegOk = ffmpegAvailable();
  let skipped = 0;
  document.querySelectorAll('#extGroups .ext-box input').forEach(cb => {
    const kind = cb.dataset.kind;
    if (!ffmpegOk && kind === 'video') {
      cb.checked = false;
      skipped++;
      return;
    }
    cb.checked = true;
  });
  refreshExtGroups();
  scheduleCompressScan();
  if (skipped > 0) {
    appendLog('未选中视频：未检测到可用的 ffmpeg（到「依赖工具」页指定后可用）', 'warn');
  }
});
document.getElementById('btnSelectNoneFilter').addEventListener('click', () => {
  document.querySelectorAll('#extGroups .ext-box input').forEach(cb => { cb.checked = false; });
  refreshExtGroups();
  scheduleCompressScan();
});
document.getElementById('btnOpenOut').addEventListener('click', () => window.openOut());
// 预检单：把“会处理什么、写到哪里、有没有坑”写成一段可读的确认文字。
// 这是批量压缩唯一一次“反悔机会”，比开始后再看日志有用得多。
function fmtBytes(n) {
  if (!n || n <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let v = n, i = 0;
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++; }
  return (i === 0 ? Math.round(v) : v.toFixed(1)) + ' ' + units[i];
}

function formatPlan(p) {
  const lines = ['将处理 ' + p.files + ' 个文件，源合计 ' + fmtBytes(p.totalBytes)];
  const kinds = [['image', '图片'], ['raw', 'RAW'], ['video', '视频']];
  const parts = kinds
    .filter(([k]) => p.byKind && p.byKind[k] && p.byKind[k].count > 0)
    .map(([k, label]) => label + ' ' + p.byKind[k].count + '（' + fmtBytes(p.byKind[k].bytes) + '）');
  if (parts.length) lines.push('  ' + parts.join(' · '));
  if (p.skipExisting > 0) lines.push('其中 ' + p.skipExisting + ' 个输出已存在：未勾选「覆盖」会自动跳过');
  lines.push('输出：' + (p.toSource ? '源文件旁（同名加 _compressed）' : p.dst));
  if (p.estimated > 0) {
    lines.push('粗估输出 ~' + fmtBytes(p.estimated) +
      (p.freeBytes > 0 ? '，目标磁盘可用 ' + fmtBytes(p.freeBytes) : ''));
  }
  (p.warnings || []).forEach(w => lines.push('注意：' + w));
  lines.push('', '确认开始？');
  return lines.join('\n');
}

let preflightBusy = false;
async function startCompress() {
  const btn = document.getElementById('btnStart');
  if (btn.dataset.running === 'true') {
    // 取消当前任务时一并清空队列：否则一个任务被取消，队列还会把后面的接着跑起来。
    if (taskQueue.length) { appendLog('已清空队列（' + taskQueue.length + ' 项）', 'info'); taskQueue = []; updateQueueBadge(); }
    window.cancelTask();
    return;
  }
  if (preflightBusy) return;
  const cfg = collectConfig();
  const sizeErr = sizeRangeError(cfg);
  if (sizeErr) { await uiAlert(sizeErr, '参数需要调整'); return; }

  if (document.getElementById('chkPreflight').checked) {
    preflightBusy = true;
    try {
      const raw = await window.planCompression(JSON.stringify(cfg));
      const plan = raw ? JSON.parse(raw) : null;
      if (!plan) {
        appendLog('预检不可用，直接开始', 'warn');
      } else if (plan.error) {
        await uiAlert('参数错误：' + plan.error, '参数需要调整');
        return;
      } else if (plan.files === 0) {
        await uiAlert('没有符合条件的文件，未开始。\n' + (plan.warnings || []).join('\n'), '没有可处理的文件');
        return;
      } else if (!(await uiConfirm({
        title: '开始前确认',
        message: formatPlan(plan),
        okText: '开始压缩',
        mono: true
      }))) {
        appendLog('已取消：预检后未开始', 'info');
        return;
      }
    } catch (e) {
      // 预检只是“多一层确认”，失败不应阻断正常流程。
      appendLog('预检失败，直接开始：' + (e && e.message ? e.message : e), 'warn');
    } finally {
      preflightBusy = false;
    }
  }
  window.startWithConfig(JSON.stringify(cfg));
}

// ===== 任务队列 =====
// 后端同一时刻只跑一个任务，所以队列只做一件事：当前任务结束后自动接上下一项。
// 队列里存的是配置快照——排队后再改界面参数，不会污染已经排好的任务。
let taskQueue = [];

function updateQueueBadge() {
  const btn = document.getElementById('btnQueue');
  const txt = document.getElementById('btnQueueText');
  if (!btn || !txt) return;
  txt.textContent = taskQueue.length ? '队列 ' + taskQueue.length + ' 项' : '加入队列';
  btn.title = taskQueue.length
    ? '队列中 ' + taskQueue.length + ' 项：再点一次清空队列'
    : '把当前参数加进队列，等当前任务结束后依次执行';
}

function queueLabel(cfg) {
  const first = (cfg.srcPaths && cfg.srcPaths.length) ? cfg.srcPaths[0] : '';
  const name = (first.replace(/[\\/]+$/, '').split(/[\\/]/).pop()) || first || '（未选源）';
  return name + ' → ' + (cfg.outputToSource ? '源文件旁' : (cfg.dstPath || '（未选输出）'));
}

document.getElementById('btnQueue').addEventListener('click', async () => {
  if (taskQueue.length) {
    appendLog('已清空队列（' + taskQueue.length + ' 项）', 'info');
    taskQueue = [];
    updateQueueBadge();
    return;
  }
  const cfg = collectConfig();
  const err = sizeRangeError(cfg);
  if (err) { await uiAlert(err, '参数需要调整'); return; }
  taskQueue.push({ cfg: cfg, label: queueLabel(cfg) });
  appendLog('已加入队列：' + queueLabel(cfg) + '（点「开始压缩」后依次执行）', 'info');
  updateQueueBadge();
});

// Go 侧任务收尾统一回调这里：先决定要不要接着跑队列，再决定要不要弹窗。
window.onCompressDone = async function (errMsg) {
  if (errMsg) appendLog('任务结束：' + errMsg, errMsg === '已取消' ? 'warn' : 'error');
  else appendLog('全部处理完成', 'success');
  if (taskQueue.length) {
    const next = taskQueue.shift();
    updateQueueBadge();
    appendLog('队列：开始下一项 ' + next.label, 'info');
    window.startWithConfig(JSON.stringify(next.cfg));
    return;
  }
  // 取消是用户自己按的，不必再弹一次确认框打扰。
  if (!errMsg) await uiAlert('全部处理完成。', '完成');
  else if (errMsg !== '已取消') await uiAlert('任务结束：' + errMsg, '任务中断');
};

document.getElementById('btnStart').addEventListener('click', startCompress);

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
let photoItems = [];        // 当前灯箱里的清单（整理=扫描结果，压缩=本次会处理的图片）
let lastViewedPath = '';    // 大图里最后看的那一张，关掉大图后网格据此定位
let photoSelection = {};    // path -> true
let photoPage = 0;
let photoAnchor = -1;       // Shift 范围选择锚点
let lastScannedSrc = '';    // 最近一次成功扫描的源目录（空 = 还没扫过）

// ===== 归档目录模板 =====
// 界面只收集「占位符模板」，真正的渲染、合法化与体检交给 Go（inspectDateFmt），
// 这样预览与实际落盘用的是同一套规则，不会出现"预览一层、落地另一层"。
const dateFmtInput = document.getElementById('sorterDateFmt');
const dateFmtPreview = document.getElementById('dateFmtPreview');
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
  let info = null;
  try {
    const raw = await window.inspectDateFmt(pattern, samplePhotoDate());
    info = raw ? JSON.parse(raw) : null;
  } catch (e) {
    info = null; // 绑定不可用（例如在浏览器里预览界面）：保持中性，别误报格式错
  }
  if (!info) {
    dateFmtPreview.classList.remove('bad');
    dateFmtPreview.textContent = '→ 2026-12';
    return;
  }

  const dir = info.dir || '';
  const unknown = info.unknown || [];
  const notes = [];
  if (info.fallback) notes.push('格式无效，已按年-月');
  if (info.empty) notes.push('无日期占位符，全部同级');
  if (info.sanitized) notes.push('非法字符已替换');
  if (unknown.length) notes.push('未识别 ' + unknown.join(' '));

  const head = dir ? '→ ' + dir + '/' : '→ （未能生成目录）';
  dateFmtPreview.textContent = head + (notes.length ? ' · ' + notes.join(' · ') : '');
  dateFmtPreview.classList.toggle('bad', !!info.fallback || !!info.sanitized || unknown.length > 0);

  const tips = [];
  if (dir) tips.push('整理后照片会放进「' + dir + '」这一层目录');
  if (info.empty) tips.push('模板里没有占位符，所有照片会平铺在输出目录的同一层');
  if (info.sanitized) tips.push('含 Windows 目录名不允许的字符（如 : ? * | " < >）或超长，已自动替换/截断');
  if (unknown.length) tips.push('这些占位符不认识：' + unknown.join(' '));
  tips.push('可用占位符：{yyyy} {yy} {mm} {m} {mon} {month} {dd} {d} {q} {qq} {ww} {w} {weekday} {hh} {nn} {ss}；用 / 分隔可建多级目录');
  dateFmtPreview.title = tips.join('\n');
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

// 整理方式二选一（移动 / 复制）。radio 组不会自动回退，恢复设置时必须
// 两个一起设置，否则从“复制”改回“移动”后会出现两个都没选中。
window.setSorterCopy = function (copy) {
  const c = document.getElementById('sorterCopy');
  const m = document.getElementById('sorterMove');
  if (c) c.checked = !!copy;
  if (m) m.checked = !copy;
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
  syncEmptyState();
  scheduleSave();
});

// 整理输出：与压缩输出各存一份，互不覆盖。
document.getElementById('btnSorterBrowseDst').addEventListener('click', async () => {
  const p = await window.browseDst();
  if (p) { document.getElementById('sorterDst').value = p; scheduleSave(); }
});
document.getElementById('btnClearSorterDst').addEventListener('click', () => {
  document.getElementById('sorterDst').value = '';
  scheduleSave();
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
  syncEmptyState();
}

// 空态只有一句说明、没有可点的出路时，新用户得自己找到顶上的「浏览」。
// 这里让空态自己带下一步：没选源 → 「选择文件夹…」，选了源 → 「扫描照片」。
// 压缩模式的空态说的是另一件事：灯箱列的是「本次会处理的图片」，
// 所以空态要么是还没选压缩源，要么是筛选条件把图片全筛掉了——两者给不同的出路。
function syncEmptyState() {
  const title = document.getElementById('photoEmptyTitle');
  const hint = document.getElementById('photoEmptyHint');
  const btn = document.getElementById('btnEmptyPick');
  const sub = document.getElementById('photoEmptySub');
  if (!hint || !btn) return;
  const setTitle = t => { if (title) title.textContent = t; };
  const setSub = t => { if (sub) sub.textContent = t; };

  if (currentMode === 'compress') {
    const src = document.getElementById('srcPath').value.trim();
    if (!src) {
      setTitle('灯箱是空的');
      hint.textContent = '选一个压缩源，灯箱会按左侧的筛选条件列出本次会处理的图片。';
      btn.textContent = '选择压缩源…';
      btn.dataset.act = 'pick-compress';
      setSub('或把文件夹直接拖进窗口');
    } else {
      setTitle('没有可预览的图片');
      hint.textContent = compressListError || '当前筛选条件下没有图片。放宽左侧的类型、体积或日期条件后会自动重新列出。';
      btn.textContent = '重新扫描';
      btn.dataset.act = 'scan-compress';
      setSub('左侧条件一改，灯箱会自己刷新');
    }
    return;
  }

  const src = document.getElementById('sorterSrc').value.trim();
  if (src) {
    setTitle('灯箱是空的');
    hint.textContent = '整理源已选好。扫描后这里会排成带归档日期的印样；照片在子文件夹里记得勾上「包含子文件夹」。';
    btn.textContent = '扫描照片';
    btn.dataset.act = 'scan';
    setSub('或把文件夹直接拖进窗口');
  } else {
    setTitle('灯箱是空的');
    hint.textContent = '选一个装满照片的文件夹，扫描后这里会排成带归档日期的印样。';
    btn.textContent = '选择文件夹…';
    btn.dataset.act = 'pick';
    setSub('或把文件夹直接拖进窗口');
  }
}
document.getElementById('btnEmptyPick').addEventListener('click', e => {
  const btn = e.currentTarget;
  const act = btn.dataset.act;
  if (act === 'scan') document.getElementById('btnScan').click();
  else if (act === 'pick-compress') document.getElementById('btnBrowseSrcDir').click();
  else if (act === 'scan-compress') scheduleCompressScan(0);
  else document.getElementById('btnSorterBrowse').click();
});
syncEmptyState();

document.getElementById('btnClearSorterSrc').addEventListener('click', () => {
  document.getElementById('sorterSrc').value = '';
  clearScanResult();
  scheduleSave();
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
  if (!src) { await uiAlert('请先选择要整理的源文件夹（点「浏览」或把文件夹拖进窗口）。', '还没有整理源'); return; }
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
  syncEmptyState();
  const dupCount = items.filter(i => i.isDuplicate).length;
  const noDate = items.filter(i => !i.date).length;
  appendLog('扫描完成：共 ' + items.length + ' 张（重复 ' + dupCount + '，待修复日期 ' + noDate + '）', 'success');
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
  let capacity = 0;
  // 写下行高后灯箱自身的高度可能跟着变（底下的页码行出现统计文字会挤压灯箱），
  // 量一次就定死会留下一条黑边。所以量到稳定为止，最多三轮。
  for (let pass = 0; pass < 3; pass++) {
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
    capacity = cols * rows;
    // 这一页实际只有几张时，别按满页的行高画：否则 12 张照片只占灯箱上半屏，
    // 下面留一大块黑。改成按"这页用得上的行数"把格子放大到 ROW_MAX 为止。
    const onPage = photoItems.length - photoPage * pageSize;
    const usedRows = onPage > 0 ? Math.ceil(Math.min(capacity, onPage) / cols) : rows;
    if (usedRows < rows) {
      rowH = Math.min(ROW_MAX, (availH - (usedRows - 1) * GRID_GAP) / usedRows);
      rows = usedRows;
    }
    grid.style.gridTemplateRows = 'repeat(' + rows + ', ' + Math.floor(rowH) + 'px)';
    grid.style.gridAutoRows = Math.floor(rowH) + 'px';
    if (Math.abs(grid.getBoundingClientRect().height - rect.height) < 1) break;
  }
  return capacity;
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
  // 先把页码行的统计写出来：它决定灯箱能分到多高，量行高之前必须定稿。
  updatePageLabel();
  if (photoItems.length === 0) return;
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
  // 告诉后端“这一页才要看”：快速翻页时上一页排队的解码任务会被丢掉，
  // 不再让十几秒的旧任务堵住新一页。
  try {
    if (window.setThumbScope) window.setThumbScope(pageItems.map(it => it.path));
  } catch (e) {}
  pageItems.forEach((it, i) => {
    const idx = start + i;
    const cell = document.createElement('div');
    cell.className = 'photo-cell' + (photoSelection[it.path] ? ' selected' : '') +
      (it.path === lastViewedPath ? ' is-current' : '');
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
    // 实况标记：live 字段 Go 侧一直给了，网格却没画——只能双击进灯箱才知道哪张是实况。
    if (it.live) {
      const live = document.createElement('span');
      live.className = 'photo-live-badge';
      live.textContent = '实况';
      live.title = '这张照片配有同名视频，双击进灯箱可播放实况';
      thumb.appendChild(live);
    }
    // 压缩清单里的 RAW：输出格式恒为 jpg，和普通图片不一样，标出来免得事后奇怪。
    if (currentMode === 'compress' && it.kind === 'raw') {
      const raw = document.createElement('span');
      raw.className = 'photo-raw-badge';
      raw.textContent = 'RAW';
      raw.title = 'RAW 固定输出 jpg，其余压缩参数照常套用';
      thumb.appendChild(raw);
    }
    const check = document.createElement('span');
    check.className = 'photo-check';
    check.innerHTML = '<svg class="icon"><use href="#i-check" xlink:href="#i-check"/></svg>';
    thumb.appendChild(check);
    cell.appendChild(thumb);

    const meta = document.createElement('div');
    meta.className = 'photo-meta';
    // 第一行只放文件名 + 帧号：文件名是这条记录唯一的名字，
    // 以前和「大小」「帧号」挤在一行，148px 的格子里只剩 9 个字符。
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
    const inferred = !!(it.date && it.dateSource && it.dateSource !== 'EXIF');
    date.className = 'photo-date' + (it.date ? '' : ' no-date') + (inferred ? ' inferred' : '');
    if (it.date) {
      // 日期本身用等宽数字。来源不是 EXIF 时不再挂一枚文字徽标：
      // 148px 的格子里「日期 + 徽标 + 大小」放不下，徽标会被挤成「文…」，
      // 三个数字互相踩。改成整行换成警示色 + 虚线下划线，来源写进 tooltip。
      const dateVal = document.createElement('span');
      dateVal.className = 'photo-date-val';
      dateVal.textContent = it.date;
      date.appendChild(dateVal);
      if (inferred) date.title = '这个日期取自' + it.dateSource + '，不是拍摄时间';
    } else if (currentMode === 'compress') {
      // 压缩不看归档日期：没有日期只是"这张没有可用的时间"，不影响会不会被压缩。
      date.textContent = '无日期';
      date.title = '没有可用的拍摄或文件时间；不影响本次压缩';
    } else {
      date.textContent = '待修复日期';
      date.title = '没有可用的拍摄/文件日期，整理后会放进「待修复日期」目录';
    }
    // 文件大小靠右：整理前最常被问的第二个数字（第一个是日期），以前卡片上根本没有。
    if (it.sizeText) {
      const size = document.createElement('span');
      size.className = 'photo-size';
      size.textContent = it.sizeText;
      date.appendChild(size);
    }
    meta.appendChild(line);
    meta.appendChild(date);
    cell.appendChild(meta);

    // 压缩模式没有「勾选」这回事：灯箱里列的就是本次会处理的全部图片，
    // 点一下不该把它移出批次（那只是自欺，压缩仍会处理它）。
    const selectable = currentMode === 'sorter';
    cell.addEventListener('click', e => { if (selectable) onPhotoClick(idx, e.shiftKey); });
    cell.addEventListener('dblclick', () => openLightboxPreview(it));
    cell.tabIndex = 0;
    if (selectable) {
      cell.setAttribute('role', 'checkbox');
      cell.setAttribute('aria-checked', photoSelection[it.path] ? 'true' : 'false');
      cell.addEventListener('keydown', e => {
        if (e.key === ' ' || e.key === 'Enter') {
          e.preventDefault();
          onPhotoClick(idx, false);
        }
      });
    } else {
      cell.setAttribute('role', 'button');
      cell.setAttribute('aria-label', '查看大图：' + it.name);
      cell.addEventListener('keydown', e => {
        if (e.key === ' ' || e.key === 'Enter') {
          e.preventDefault();
          openLightboxPreview(it);
        }
      });
    }
    grid.appendChild(cell);
  });
  updatePageLabel();
  // 首次渲染时字体/折叠区可能还没定稿，量到的可用高度偏小，灯箱会只铺两行
  // 就留下大片空桌。等布局稳定后再量一次；页大小没变就不重画，不会抖动。
  clearTimeout(gridSettleTimer);
  gridSettleTimer = setTimeout(() => {
    if (photoItems.length === 0) return;
    const next = measureGrid();
    if (next && next !== pageSize) relayoutGrid();
  }, 120);
}

function loadThumb(imgEl, path) {
  let tries = 0;
  let upgradeScheduled = false;
  // 网格图先用文件内嵌的小缩略图（几毫秒），清晰版解码完（几百毫秒）再换上去，
  // 避免用户对着空格子等。
  const UPGRADE_DELAYS = [500, 1400, 2800];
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
      if (!upgradeScheduled) {
        upgradeScheduled = true;
        UPGRADE_DELAYS.forEach(ms => setTimeout(async () => {
          let better = '';
          try { better = (await window.getThumb(path)) || ''; } catch (e) { return; }
          if (!better || better === imgEl.src) return;
          // 先解码进内存再换 src，避免替换瞬间闪一下空白。
          const probe = new Image();
          probe.onload = () => { imgEl.src = better; };
          probe.src = better;
        }, ms));
      }
    } else if (tries++ < 25) {
      // 后端已判定解不开就别等了，直接给结论。
      let failed = false;
      try { failed = !!(await window.thumbFailed(path)); } catch (e) {}
      if (failed) {
        imgEl.outerHTML = '<span class="thumb-ph">无法预览</span>';
        return;
      }
      setTimeout(tick, 120);
    } else {
      imgEl.outerHTML = '<span class="thumb-ph">无法预览</span>';
    }
  };
  tick();
}

function onPhotoClick(idx, shift) {
  const it = photoItems[idx];
  lastViewedPath = '';
  document.querySelectorAll('.photo-cell.is-current').forEach(c => c.classList.remove('is-current'));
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
  // 勾选变了，"已选 N 张 / 可删重复 N 张"必须跟着变——以前这里漏了，
  // 页码行上的数字要等下一次翻页才更新。
  updatePageLabel();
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
  const stats = document.getElementById('sorterStats');
  const del = document.getElementById('btnDeleteDup');

  // 压缩模式：灯箱列的是「本次会处理的图片」，没有勾选也没有重复项可讲。
  // 这里只回答两个问题：有多少张、有没有被截断、另外还有多少视频（灯箱画不出来）。
  if (currentMode === 'compress') {
    if (stats) {
      if (!photoItems.length) {
        stats.textContent = '';
      } else {
        const bits = ['本次 <b>' + photoItems.length + '</b> 张'];
        const meta = compressListMeta;
        if (meta && meta.truncated) {
          bits.push('<span class="stat-warn" title="清单只列前 ' + photoItems.length +
            ' 张；本次实际会处理 ' + meta.total + ' 张，压缩不受影响">仅列前 ' + photoItems.length + ' 张</span>');
        }
        if (meta && meta.videos > 0) {
          bits.push('<span title="视频不解码成图，所以不进灯箱；压缩时照常处理">另有视频 <b>' +
            meta.videos + '</b></span>');
        }
        stats.innerHTML = bits.join('');
      }
    }
    if (del) del.disabled = true;
    return;
  }

  const selectedCount = Object.keys(photoSelection).length;
  // 把“勾选里有多少是重复项”直接写出来：删除按钮只处理这些，
  // 否则用户会以为它是“删掉当前所有重复项”。
  const dupSelected = photoItems.filter(it => it.isDuplicate && photoSelection[it.path]).length;
  const dupTotal = photoItems.filter(it => it.isDuplicate).length;
  const noDate = photoItems.filter(it => !it.date).length;
  const inferred = photoItems.filter(it => it.date && it.dateSource && it.dateSource !== 'EXIF').length;
  // 批次统计：以前只有"已选 N 张"，扫了多少、有多少重复、多少待修复都得去翻记录。
  if (stats) {
    if (!photoItems.length) {
      stats.textContent = '';
    } else {
      const bits = ['共 <b>' + photoItems.length + '</b> 张', '已选 <b>' + selectedCount + '</b>'];
      if (dupTotal) bits.push('<span class="stat-warn">重复 <b>' + dupTotal + '</b></span>');
      // 卡片上"虚线日期"是什么意思，这里给一句人话：这些日期不是拍摄时间。
      if (inferred) bits.push('<span title="这些照片的归档日期取自文件名或文件时间，不是 EXIF 拍摄时间；卡片上用虚线标出">推定日期 <b>' + inferred + '</b></span>');
      if (noDate) bits.push('<span class="stat-warn">待修复日期 <b>' + noDate + '</b></span>');
      stats.innerHTML = bits.join('');
    }
  }
  if (del) {
    del.title = dupSelected
      ? '把已勾选的 ' + dupSelected + ' 张重复项移入 Windows 回收站（可还原）'
      : '只处理已勾选的重复项；当前勾选了 ' + dupSelected + ' 张';
    del.disabled = dupSelected === 0;
  }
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
// “删除重复项”只对勾选项生效，所以需要一个“一次勾上全部重复项”的入口。
document.getElementById('btnSelectDup').addEventListener('click', () => {
  photoSelection = {};
  photoItems.forEach(it => { if (it.isDuplicate) photoSelection[it.path] = true; });
  document.querySelectorAll('.photo-cell').forEach(c => {
    const i = parseInt(c.dataset.idx);
    const on = !!photoSelection[photoItems[i].path];
    c.classList.toggle('selected', on);
    c.setAttribute('aria-checked', on ? 'true' : 'false');
  });
  updatePageLabel();
});

// 目标路径预览：与 Go 侧 BuildTarget 的分流规则一致
// （重复 → 重复照片/、无日期 → 待修复日期/、按扩展名 → 再下一层），
// 让确认框里显示的就是文件真正会去的地方。
async function previewTarget(it, dest, dateFmt, byType) {
  const sep = dest.indexOf('\\') >= 0 ? '\\' : '/';
  const parts = [dest.replace(/[\\/]+$/, '')];
  if (it.isDuplicate) {
    parts.push('重复照片');
  } else if (!it.date) {
    parts.push('待修复日期');
  } else {
    let dir = '';
    try { dir = await window.previewDateFmt(dateFmt, it.date); } catch (e) { dir = ''; }
    if (dir) parts.push(...dir.split('/'));
    if (byType) {
      const m = /\.([^.\\/]+)$/.exec(it.name || '');
      parts.push(m ? m[1].toLowerCase() : '其他');
    }
  }
  parts.push(it.name || '');
  return parts.join(sep);
}

async function startOrganize() {
  const btn = document.getElementById('btnOrganize');
  // 整理也能取消：按钮在处理中会变成「取消整理」。
  if (btn.dataset.running === 'true') {
    window.cancelTask();
    return;
  }
  const paths = Object.keys(photoSelection);
  if (paths.length === 0) { await uiAlert('请先在灯箱里勾选要整理的照片。', '还没有选中照片'); return; }
  const dest = document.getElementById('sorterDst').value.trim();
  if (!dest) { await uiAlert('请先在上方「整理输出」选择输出目录。', '还没有整理输出'); return; }
  const cfg = {
    dest: dest,
    dateFmt: dateFmtInput.value.trim(),
    byType: document.getElementById('sorterByType').checked,
    copy: document.getElementById('sorterCopy').checked,
    cleanEmpty: document.getElementById('chkCleanEmpty').checked,
    paths: paths
  };
  const byPath = new Map(photoItems.map(it => [it.path, it]));
  const picked = paths.map(p => byPath.get(p)).filter(Boolean);
  if (picked.length === 0) { await uiAlert('勾选的照片已不在当前列表中，请重新扫描。', '列表已过期'); return; }
  const dups = picked.filter(it => it.isDuplicate).length;
  const noDate = picked.filter(it => !it.isDuplicate && !it.date).length;

  // 确认框里列出前三条真实目标路径：移动是不可逆的位置变更，必须让人看清去哪。
  const samples = [];
  for (const it of picked.slice(0, 3)) {
    samples.push('  · ' + await previewTarget(it, dest, cfg.dateFmt, cfg.byType));
  }
  const lines = [
    '将把 ' + picked.length + ' 张照片' + (cfg.copy ? '复制到：' : '移动到：'),
    dest,
    '',
    ...samples
  ];
  if (picked.length > samples.length) lines.push('  …等共 ' + picked.length + ' 张');
  if (dups || noDate) {
    const extra = [];
    if (dups) extra.push(dups + ' 张重复项归入「重复照片」');
    if (noDate) extra.push(noDate + ' 张无有效日期归入「待修复日期」');
    lines.push('', '其中 ' + extra.join('，') + '。');
  }
  if (!cfg.copy && cfg.cleanEmpty) lines.push('', '整理后会清理源目录中的空文件夹（源根目录保留）。');
  lines.push('', cfg.copy
    ? '源文件保留在原处；完成后可用「撤销上次整理」回收本次副本。'
    : '移动后这些文件将从源目录消失；完成后可用「撤销上次整理」搬回。');
  if (!(await uiConfirm({
    title: cfg.copy ? '确认复制' : '确认移动',
    message: lines.join('\n'),
    okText: cfg.copy ? '开始复制' : '开始移动',
    mono: true
  }))) return;

  appendLog('开始' + (cfg.copy ? '复制' : '移动') + ' ' + picked.length + ' 张到 ' + dest +
    (cfg.dateFmt ? '（日期目录 ' + cfg.dateFmt + '）' : ''), 'info');
  setProgress(0, '整理中…');
  // 按钮状态由 Go 在参数校验通过后设置，避免校验失败时按钮永久停在“整理中…”。
  window.organizePhotos(JSON.stringify(cfg));
}
document.getElementById('btnOrganize').addEventListener('click', startOrganize);

// 整理完成/失败/取消回调：Go 侧返回本次成功移动的路径；复制模式下源文件仍在，保留列表。
window.onOrganizeDone = function(movedPaths, copyMode, canceled) {
  // 先复位按钮：即使后面重画网格出错，也不能把界面卡在“整理中…”。
  document.getElementById('btnOrganizeText').textContent = '开始整理';
  document.getElementById('btnOrganize').dataset.running = 'false';
  document.getElementById('btnOrganize').querySelector('use').setAttribute('href', '#i-play');
  if (Array.isArray(movedPaths) && movedPaths.length > 0 && !copyMode) {
    const gone = new Set(movedPaths);
    photoItems = photoItems.filter(it => !gone.has(it.path));
    gone.forEach(p => { delete photoSelection[p]; });
  }
  // 页大小是动态算出来的，页数要用同一个函数，别再用写死的常量。
  const pages = pageCount();
  if (photoPage >= pages) photoPage = pages - 1;
  renderPhotoGrid();
  // 取消时进度条已由 Go 写成“已取消：完成 x/y”，别再覆盖成 0。
  if (!canceled) {
    setProgress(100, photoItems.length ? '已选 ' + Object.keys(photoSelection).length + ' 张' : '整理完成');
  }
};

document.getElementById('btnDeleteDup').addEventListener('click', async function() {
  // 只删「已勾选 且 是重复项」的文件：按钮就在“已选 N 张”旁边，
  // 若忽略勾选状态一次删掉全部重复项，很容易误删用户没打算处理的照片。
  // 重复组里“保留的那一张”扫描时不会标 isDuplicate，所以永远删不到它。
  const toDelete = photoItems
    .filter(it => it.isDuplicate && photoSelection[it.path])
    .map(it => it.path);
  if (toDelete.length === 0) {
    const totalDup = photoItems.filter(it => it.isDuplicate).length;
    await uiAlert(totalDup > 0
      ? '当前没有勾选任何重复项。可点「仅选重复」一次选中全部 ' + totalDup + ' 张，再删除。'
      : '当前扫描结果里没有重复项。', '没有可删除的重复项');
    return;
  }
  if (!(await uiConfirm({
    title: '删除重复项',
    message: '将把已勾选的 ' + toDelete.length + ' 张重复项移入 Windows 回收站。\n'
      + '每组保留的那一张不会被删；其他已勾选的非重复照片也不受影响。\n'
      + '需要时可从回收站还原。',
    okText: '移入回收站'
  }))) return;
  let done = [];
  try {
    // Go 返回真正移走的路径：失败的项（占用、只读、回收站不可用）要留在灯箱里，
    // 否则界面显示“已移入回收站”，磁盘上其实还在。
    done = JSON.parse(await window.deleteDuplicates(JSON.stringify(toDelete)) || '[]') || [];
  } catch (e) {
    appendLog('删除重复项失败：' + (e && e.message ? e.message : e), 'error');
    return;
  }
  appendLog('已把 ' + done.length + ' 张重复项移入回收站', 'success');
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

// ===== 撤销上次整理 =====
// 整理完成后 Go 会在归档目录写 .archiveprep/undo-*.json；这里只负责确认与反馈。
document.getElementById('btnUndoOrganize').addEventListener('click', async () => {
  const btn = document.getElementById('btnUndoOrganize');
  if (btn.dataset.running === 'true') return;
  const dest = document.getElementById('sorterDst').value.trim();
  if (!dest) { await uiAlert('撤销需要先在上方「整理输出」里填归档目录。', '还没有整理输出'); return; }
  if (!(await uiConfirm({
    title: '撤销上次整理',
    message: '将撤销「' + dest + '」的上一次整理：\n'
      + '· 移动模式：把照片搬回原位置（原位置已有同名文件时跳过，绝不覆盖）\n'
      + '· 复制模式：把上次生成的副本移入回收站（大小已变的副本会跳过，源文件不受影响）',
    okText: '开始撤销'
  }))) return;
  btn.dataset.running = 'true';
  btn.textContent = '撤销中…';
  appendLog('开始撤销上次整理：' + dest, 'info');
  window.undoLastOrganize(dest);
});

window.onUndoDone = function(out, errMsg) {
  const btn = document.getElementById('btnUndoOrganize');
  btn.dataset.running = 'false';
  btn.textContent = '撤销上次整理';
  if (errMsg) {
    appendLog('撤销失败：' + errMsg, 'error');
    setProgress(0, '撤销失败');
    return;
  }
  out = out || {};
  const bits = [];
  if (out.restored) bits.push('搬回 ' + out.restored + ' 张');
  if (out.removed) bits.push('副本移入回收站 ' + out.removed + ' 张');
  if (out.skipped) bits.push('跳过 ' + out.skipped + ' 张');
  if (out.failed) bits.push('失败 ' + out.failed + ' 张');
  appendLog('撤销完成：' + (bits.join('，') || '没有需要处理的文件'), out.failed ? 'warn' : 'success');
  (out.details || []).forEach(d => appendLog('  · ' + d, 'info'));
  setProgress(100, '撤销完成');
  // 源文件回来了：若整理源还在，重扫一次让灯箱同步（Go 侧已先放开 running）。
  if (document.getElementById('sorterSrc').value.trim()) {
    document.getElementById('btnScan').click();
  }
};

// 大图预览：灯箱里看一张放大的印样。
// Go 侧要按原图重采样，通常要几百毫秒，所以先开灯箱显示"载入中"。
// previewToken 用来作废上一次的轮询：连点两张时，先返回的旧图不能盖掉新图。
let previewToken = 0;
let previewIndex = -1;
// 灯箱当前翻阅的清单：整理模式是扫出来的照片表，压缩模式是“本次会处理的图片”
// （两份结构相同，只用到 path/name/live）。翻页、计数、预热都按这一份走。
let previewList = [];

// 缩放/平移只改 transform：重排会让大图在缩放时抖动，也会把顶栏按钮挤走。
const zoom = { s: 1, x: 0, y: 0 };
const ZOOM_MIN = 1, ZOOM_MAX = 8;

function previewEl() {
  const video = document.getElementById('previewVideo');
  if (video && !video.hidden) return video;
  return document.getElementById('previewImg');
}

function applyZoom() {
  const el = previewEl();
  if (el) el.style.transform = 'translate(' + zoom.x + 'px,' + zoom.y + 'px) scale(' + zoom.s + ')';
  const zl = document.getElementById('previewZoom');
  if (zl) zl.textContent = Math.round(zoom.s * 100) + '%';
}

function resetZoom() {
  zoom.s = 1; zoom.x = 0; zoom.y = 0;
  const img = document.getElementById('previewImg');
  const video = document.getElementById('previewVideo');
  if (img) img.style.transform = '';
  if (video) video.style.transform = '';
  const zl = document.getElementById('previewZoom');
  if (zl) zl.textContent = '100%';
}

// zoomAt 以某个屏幕坐标为锚点缩放：放大时“鼠标下的那一点”保持不动。
function zoomAt(next, cx, cy) {
  next = Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, next));
  if (next === zoom.s) return;
  const stage = document.getElementById('previewStage');
  if (!stage) return;
  const r = stage.getBoundingClientRect();
  const ox = cx - (r.left + r.width / 2);
  const oy = cy - (r.top + r.height / 2);
  const k = next / zoom.s;
  zoom.x = ox - k * (ox - zoom.x);
  zoom.y = oy - k * (oy - zoom.y);
  zoom.s = next;
  if (zoom.s === 1) { zoom.x = 0; zoom.y = 0; } // 回到 1x 就居中，免得残留偏移
  applyZoom();
}

function zoomCenter(factor) {
  zoomAt(zoom.s * factor, window.innerWidth / 2, window.innerHeight / 2);
}

function updatePreviewCount() {
  const el = document.getElementById('previewCount');
  if (!el) return;
  el.textContent = previewIndex >= 0 ? (previewIndex + 1) + ' / ' + previewList.length : '';
}

// 实况（Live Photo）：只有配对到同名视频时按钮才出现。
function liveAutoplayOn() {
  const el = document.getElementById('chkLiveAutoplay');
  return !!(el && el.checked);
}

function updateLiveButton(it) {
  const btn = document.getElementById('btnPreviewLive');
  if (!btn) return;
  btn.classList.remove('playing');
  btn.hidden = !(it && it.live);
  btn.title = it && it.live ? '播放实况（L）' : '';
  // 自动播放放在缩略图之后：先让人看到照片，再动起来更自然。
  if (it && it.live && liveAutoplayOn()) {
    const token = previewToken;
    setTimeout(() => { if (token === previewToken && previewIndex >= 0) playLive(); }, 280);
  }
}

function stopLive() {
  const video = document.getElementById('previewVideo');
  if (video) {
    try { video.pause(); } catch (e) { /* 忽略：还没载入时 pause 会抛 */ }
    video.hidden = true;
  }
  const img = document.getElementById('previewImg');
  if (img) img.hidden = false;
  const btn = document.getElementById('btnPreviewLive');
  if (btn) btn.classList.remove('playing');
}

async function playLive() {
  const it = previewList[previewIndex];
  if (!it || !it.live) return;
  const video = document.getElementById('previewVideo');
  const img = document.getElementById('previewImg');
  const status = document.getElementById('previewStatus');
  const btn = document.getElementById('btnPreviewLive');
  if (!video || !img) return;
  if (!video.hidden && !video.paused) { video.pause(); return; }

  status.textContent = '准备实况…';
  status.classList.remove('idle');
  let res = null;
  try {
    const raw = await window.getLiveVideo(it.path);
    res = raw ? JSON.parse(raw) : null;
  } catch (e) {
    res = null;
  }
  if (!res || res.error || !res.url) {
    const msg = (res && res.error) || '实况不可用';
    status.textContent = msg;
    appendLog('实况播放失败：' + msg, 'warn');
    return;
  }
  video.src = res.url;
  video.hidden = false;
  img.hidden = true;
  video.onended = () => { stopLive(); updatePreviewStatus(); };
  status.classList.add('idle');
  if (btn) btn.classList.add('playing');
  if (res.note) appendLog('实况：' + res.note, 'info');
  try { await video.play(); } catch (e) { /* 自动播放被拦时用户可以再点一次 */ }
}

function updatePreviewStatus() {
  const status = document.getElementById('previewStatus');
  if (status) status.classList.add('idle');
}

// openLightboxPreview：两种模式共用的大图入口。
// 清单就是当前灯箱里的这一份（整理=扫描结果，压缩=本次会处理的图片）。
function openLightboxPreview(it) {
  previewList = photoItems;
  previewPhoto(it);
}

function previewPhoto(it) {
  previewIndex = previewList.findIndex(x => x.path === it.path);
  if (previewIndex < 0) return;
  updatePreviewNav();
  updatePreviewCount();
  const token = ++previewToken;
  const overlay = document.getElementById('previewOverlay');
  const img = document.getElementById('previewImg');
  const status = document.getElementById('previewStatus');
  const nameEl = document.getElementById('previewName');

  stopLive();
  resetZoom();
  if (img) {
    img.removeAttribute('src');
    img.hidden = false;
  }
  if (nameEl) {
    nameEl.textContent = it.name;
    nameEl.title = it.path || it.name;
  }
  if (status) {
    status.textContent = '载入中…';
    status.classList.remove('idle');
  }
  overlay.classList.remove('hidden');
  updateLiveButton(it);

  // 网格里已经有的小图先顶上：大图解码要几百毫秒（2400 万像素），
  // 先给一张模糊的缩略图，界面立刻有反馈，清晰版到了再换。
  let placeholder = '';
  const cellImg = document.querySelector('.photo-cell[data-idx="' + previewIndex + '"] img');
  if (cellImg && cellImg.src) {
    placeholder = cellImg.src;
    img.src = placeholder;
    img.classList.add('is-placeholder');
  }

  let tries = 0;
  const tick = async () => {
    if (token !== previewToken) return;
    let url = '';
    try { url = (await window.getLargeThumb(it.path)) || ''; } catch (e) { url = ''; }
    if (token !== previewToken) return; // 期间又打开了别的照片
    if (url) {
      if (url === placeholder) return; // 后端只回落到同一张小图，等下一轮
      img.classList.remove('is-placeholder');
      img.src = url;
      if (status) status.classList.add('idle');
    } else if (tries++ < 90) {
      let failed = false;
      try { failed = !!(await window.previewFailed(it.path)); } catch (e) {}
      if (failed && status) {
        status.textContent = '没有可用的预览';
        return;
      }
      setTimeout(tick, 70);
    } else if (status) {
      status.textContent = '没有可用的预览';
    }
  };
  tick();

  // 预热前后各两张：按空格/方向键翻页时大多已经解码好了。
  try {
    if (window.warmPreview) {
      const near = [];
      for (let d = -2; d <= 2; d++) {
        const j = previewIndex + d;
        if (j >= 0 && j < previewList.length) near.push(previewList[j].path);
      }
      window.warmPreview(near);
    }
  } catch (e) {}
}

function closePreview() {
  // 关之前先记住「最后看的是哪一张」：在大图里往后翻了十几张，
  // 关掉却跳回打开前那一页，等于把人送回起点。
  const last = previewIndex >= 0 ? previewList[previewIndex] : null;
  previewToken++;
  previewIndex = -1;
  stopLive();
  resetZoom();
  const v = document.getElementById('previewVideo');
  if (v) v.removeAttribute('src');
  const img = document.getElementById('previewImg');
  if (img) img.classList.remove('is-placeholder');
  document.getElementById('previewOverlay').classList.add('hidden');
  if (last && last.path) focusGridOnPath(last.path);
}

// 把灯箱定位到某一张：翻到它所在页、高亮、滚进视口。
function focusGridOnPath(path) {
  const idx = photoItems.findIndex(x => x.path === path);
  if (idx < 0) return;
  lastViewedPath = path;
  const target = Math.floor(idx / Math.max(1, pageSize));
  if (target !== photoPage) {
    photoPage = target;
    renderPhotoGrid();
  } else {
    markCurrentCell();
  }
  const cell = document.querySelector('.photo-cell[data-idx="' + idx + '"]');
  if (cell && cell.scrollIntoView) cell.scrollIntoView({ block: 'nearest' });
}

function markCurrentCell() {
  document.querySelectorAll('.photo-cell').forEach(c => {
    const i = parseInt(c.dataset.idx, 10);
    const it = photoItems[i];
    c.classList.toggle('is-current', !!(it && it.path === lastViewedPath));
  });
}

// 灯箱里直接翻上一张/下一张；到头就停住（不循环，避免看串）。
function updatePreviewNav() {
  const prev = document.getElementById('btnPreviewPrev');
  const next = document.getElementById('btnPreviewNext');
  if (!prev || !next) return;
  prev.disabled = previewIndex <= 0;
  next.disabled = previewIndex < 0 || previewIndex >= previewList.length - 1;
}

function stepPreview(delta) {
  if (previewIndex < 0) return;
  const next = previewIndex + delta;
  if (next < 0 || next >= previewList.length) return;
  previewPhoto(previewList[next]);
}

document.getElementById('btnPreviewPrev').addEventListener('click', () => stepPreview(-1));
document.getElementById('btnPreviewNext').addEventListener('click', () => stepPreview(1));
document.getElementById('btnPreviewClose').addEventListener('click', closePreview);
document.getElementById('btnPreviewLive').addEventListener('click', playLive);

// 滚轮缩放：以鼠标位置为锚点；ctrl+滚轮同效（触控板捏合会带 ctrlKey）。
(function bindPreviewZoom() {
  const stage = document.getElementById('previewStage');
  if (!stage) return;
  stage.addEventListener('wheel', e => {
    e.preventDefault();
    const step = e.deltaY < 0 ? 1.12 : 1 / 1.12;
    zoomAt(zoom.s * step, e.clientX, e.clientY);
  }, { passive: false });

  stage.addEventListener('dblclick', e => {
    e.preventDefault();
    if (zoom.s > 1.01) resetZoom();
    else zoomAt(2.5, e.clientX, e.clientY);
  });

  // 放大后拖动平移：只在真的拖动时改坐标，单纯点击仍可关闭灯箱。
  let dragging = false, moved = false, sx = 0, sy = 0, ox = 0, oy = 0;
  stage.addEventListener('mousedown', e => {
    if (zoom.s <= 1.01 || e.button !== 0) return;
    dragging = true; moved = false;
    sx = e.clientX; sy = e.clientY; ox = zoom.x; oy = zoom.y;
    stage.classList.add('dragging');
    e.preventDefault();
  });
  window.addEventListener('mousemove', e => {
    if (!dragging) return;
    const dx = e.clientX - sx, dy = e.clientY - sy;
    if (Math.abs(dx) + Math.abs(dy) > 3) moved = true;
    zoom.x = ox + dx; zoom.y = oy + dy;
    applyZoom();
  });
  window.addEventListener('mouseup', () => {
    if (!dragging) return;
    dragging = false;
    stage.classList.remove('dragging');
    if (moved) stage.dataset.justDragged = '1';
    setTimeout(() => { delete stage.dataset.justDragged; }, 60);
  });
  // 点空白处关闭：1x 且不是拖完松开的那一下，避免误关。
  stage.addEventListener('click', e => {
    if (e.target !== stage || zoom.s > 1.01 || stage.dataset.justDragged) return;
    closePreview();
  });
})();

// ===== 辅助函数（压缩模式） =====
function setSrcPath(path) {
  document.getElementById('srcPath').value = path;
  document.getElementById('srcPath').dataset.paths = JSON.stringify([path]);
  updateCompressScanBtn();
  scheduleSave();
}

// ===== 提示条 =====
// 运行记录默认折叠，而"扫描完成""删除失败""撤销结果"这类结果以前只写进折叠面板，
// 等于没有反馈。error / warn / success 三级在这里浮出来，点一下或 4 秒后自己走。
let lastToastText = '';
let lastToastAt = 0;
// 提示条贴在"内容区底沿"之上，并且水平居中：
// 右下角是「撤销上次整理 / 删除重复项 / 开始整理」，右侧中部是「本次」摘要，
// 压在它们上面等于用反馈挡住操作。居中 + 顶到那一排之上，两种模式都不遮控件。
function placeToasts() {
  const box = document.getElementById('toasts');
  if (!box) return;
  const candidates = ['.sorter-pager', '.params-bar', '.bottom-section'];
  let top = null;
  for (const sel of candidates) {
    const el = document.querySelector(sel);
    if (!el || !el.offsetParent) continue;
    const t = el.getBoundingClientRect().top;
    if (top === null || t < top) top = t;
  }
  box.style.bottom = (top === null ? 16 : Math.max(16, Math.round(window.innerHeight - top + 10))) + 'px';
}
window.addEventListener('resize', placeToasts);

function showToast(text, level) {
  const box = document.getElementById('toasts');
  if (!box) return;
  const now = Date.now();
  // 连点触发的同一条消息只留一条，别刷屏。
  if (text === lastToastText && now - lastToastAt < 1500) return;
  lastToastText = text; lastToastAt = now;
  placeToasts();
  const el = document.createElement('div');
  el.className = 'toast ' + (level || 'info');
  el.textContent = String(text);
  const drop = () => {
    if (!el.parentNode) return;
    el.classList.add('leaving');
    setTimeout(() => { if (el.parentNode) el.parentNode.removeChild(el); }, 200);
  };
  el.addEventListener('click', drop);
  box.appendChild(el);
  while (box.children.length > 3) box.removeChild(box.firstChild);
  setTimeout(drop, level === 'error' ? 6500 : 4000);
}

// 运行记录折叠时的未读计数：折叠不等于"没发生"。
let logUnread = 0;
let logUnreadError = false;
function refreshLogBadge() {
  const badge = document.getElementById('logBadge');
  if (!badge) return;
  if (logExpanded()) { logUnread = 0; logUnreadError = false; }
  badge.dataset.count = String(logUnread);
  badge.textContent = logUnread > 0 ? (logUnread > 99 ? '99+' : String(logUnread)) : '';
  badge.classList.toggle('has-error', logUnreadError);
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
  if (!logExpanded()) {
    logUnread++;
    if (level === 'error') logUnreadError = true;
  }
  refreshLogBadge();
  // 只有"需要被看见"的三级才浮出来；info 级（进度类）继续只写记录。
  if (level === 'error' || level === 'warn' || level === 'success') showToast(text, level);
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

function collectConfig() {
  const enabledExts = {};
  const ffmpegOk = ffmpegAvailable();
  // 缺 ffmpeg 时视频不该入队：界面上它已置灰，若仍按勾选态提交，
  // 整批文件会在运行时逐个报“未找到 ffmpeg”，最后以失败收场。
  const skipKind = kind => !ffmpegOk && kind === 'video';
  document.querySelectorAll('.ext-box input:checked').forEach(cb => {
    if (skipKind(cb.dataset.kind)) return;
    enabledExts[cb.dataset.ext] = true;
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

  const hw = navigator.hardwareConcurrency || 4;
  const workers = Math.max(2, Math.min(8, hw - 2));

  let srcPaths = [];
  try { srcPaths = JSON.parse(document.getElementById('srcPath').dataset.paths || '[]'); } catch(e) {}

  return {
    srcPaths: srcPaths,
    dstPath: document.getElementById('compressDst').value,
    ratio: parseInt(document.getElementById('ratioSlider').value) / 100,
    quality: parseInt(document.getElementById('qualitySlider').value),
    maxDim: parseInt(document.getElementById('maxSlider').value),
    videoMaxDim: parseInt(document.getElementById('videoMaxSlider').value) || 0,
    recursive: document.getElementById('chkRecursive').checked,
    overwrite: document.getElementById('chkOverwrite').checked,
    preserveStructure: document.getElementById('chkPreserveStructure').checked,
    outputToSource: document.getElementById('chkOutputToSource').checked,
    workers: workers,
    enableImage: imgOn,
    enableRaw: rawOn,
    enableVideo: vidOn,
    enabledExts: enabledExts,
    // 只保留「小于多少就不处理」的门槛：上限在批量压缩里几乎没有正当用途，
    // 却很容易被填成“什么都不压”。RAW 与静态图共用图片门槛。
    imageMinSize: mbToBytes('imgMinSize'),
    videoMinSize: mbToBytes('vidMinSize'),
    // Go 侧字段是 time.Time：必须传 RFC3339 字符串或 null，传数字会直接反序列化失败。
    // 日期输入按本地时间解析；截止时间加一天以包含所选日期的整天。
    modifiedAfter: isoOrNull(document.getElementById('dateFrom').value, 0),
    modifiedBefore: isoOrNull(document.getElementById('dateTo').value, 86400000),
    namePattern: document.getElementById('namePattern').value.trim(),
    excludePresets: excludePresets,
    excludePatterns: excludePatterns,
    videoCRF: parseInt(document.getElementById('crfSlider').value),
    videoAudioCopy: document.getElementById('chkAudioCopy').checked,
    imageFormat: document.getElementById('imageFormat').value,
    // 元数据：默认全保留；关掉「保留文件时间」时校准无意义，提交时一并置 false。
    keepShootInfo: document.getElementById('chkKeepShootInfo').checked,
    keepFileTimes: document.getElementById('chkKeepFileTimes').checked,
    useShootTime: document.getElementById('chkKeepFileTimes').checked &&
      document.getElementById('chkShootTimeFix').checked,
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
  kv('video_max', document.getElementById('videoMaxSlider').value);
  kv('recursive', checked('chkRecursive'));
  kv('overwrite', checked('chkOverwrite'));
  kv('preflight', checked('chkPreflight'));
  kv('close_to_tray', checked('chkCloseToTray'));
  kv('preserve_structure', checked('chkPreserveStructure'));
  kv('output_to_source', checked('chkOutputToSource'));
  kv('meta_shoot_info', checked('chkKeepShootInfo'));
  kv('meta_file_times', checked('chkKeepFileTimes'));
  kv('meta_shoot_fix', checked('chkShootTimeFix'));
  kv('audio_copy', checked('chkAudioCopy'));
  kv('exclude_archive', checked('chkExcludeArchive'));
  kv('exclude_cache', checked('chkExcludeCache'));
  // 体积门槛：图片与视频各一个；旧版的 filter_*_max_mb 只读不写（见 Go 侧迁移）。
  kv('filter_image_min_mb', document.getElementById('imgMinSize').value || '0');
  kv('filter_video_min_mb', document.getElementById('vidMinSize').value || '0');
  kv('filter_name', document.getElementById('namePattern').value);
  kv('filter_date_from', document.getElementById('dateFrom').value);
  kv('filter_date_to', document.getElementById('dateTo').value);
  kv('exclude_rules', document.getElementById('excludeRules').value);
  kv('image_format', document.getElementById('imageFormat').value);

  ['image', 'raw', 'video'].forEach(kind => {
    const g = document.getElementById('ext_group_' + kind);
    const parts = [];
    g.querySelectorAll('.ext-box input').forEach(cb => {
      parts.push(cb.dataset.ext + '=' + (cb.checked ? '1' : '0'));
    });
    kv('exts_' + kind, 'v2:' + parts.join(','));
    kv('enable_' + kind, g.querySelectorAll('.ext-box input:checked').length > 0 ? '1' : '0');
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
  // 输入输出按模式各存一份：压缩与整理互不覆盖。
  kv('compress_dst', document.getElementById('compressDst').value);

  // 整理模式设置
  kv('sorter_src', document.getElementById('sorterSrc').value);
  kv('sorter_dst', document.getElementById('sorterDst').value);
  kv('sorter_datefmt', document.getElementById('sorterDateFmt').value.trim() || '{yyyy}-{mm}');
  kv('sorter_bytype', checked('sorterByType'));
  kv('sorter_copy', checked('sorterCopy'));
  kv('sorter_recursive', checked('sorterRecursive'));
  kv('sorter_clean_empty', checked('chkCleanEmpty'));
  kv('sorter_live_autoplay', checked('chkLiveAutoplay'));
  kv('lightbox', checked('chkLightbox'));
  // 上次停在哪个模式，下次启动直接回到那里。
  kv('last_mode', currentMode);
  return lines.join('\n');
};

// ===== 自动保存 =====
// 以前只有“按下开始”才写盘：改了源、输出或外部程序路径又关掉窗口，下次启动全白改。
// 现在任意输入变化后延迟写一次（防抖），整份 ini 交给 Go 覆盖写。
// 注意 settingsReady：启动时 Go 会逐键恢复界面，那些赋值不该被当成用户操作存回去，
// 否则会存下一份“恢复了一半”的配置。用户第一次点/敲之后才允许自动保存。
let saveTimer = 0;
let settingsReady = false;

function flushSettings() {
  clearTimeout(saveTimer);
  saveTimer = 0;
  if (!settingsReady) return;
  try {
    if (window.buildSettingsIni && window.saveSettings) window.saveSettings(window.buildSettingsIni());
  } catch (e) {}
}

function scheduleSave() {
  if (!settingsReady) return;
  clearTimeout(saveTimer);
  saveTimer = setTimeout(flushSettings, 700);
}

function enableAutoSave() {
  settingsReady = true;
  // 第一次交互后补写一次：拖入路径、点按钮这类不经 change 事件的改动也能落盘。
  scheduleSave();
}

window.flushSettings = flushSettings;
window.scheduleSave = scheduleSave;
// 拖动、键盘、滚轮、拖入文件都算“用户动过了”：从这一刻起才允许自动保存，
// 免得把启动时逐键恢复的中间状态写回去。
['pointerdown', 'keydown', 'wheel', 'drop'].forEach(ev => {
  document.addEventListener(ev, enableAutoSave, { capture: true, once: true });
});
document.addEventListener('change', scheduleSave, true);
document.addEventListener('input', scheduleSave, true);
// 关窗/刷新前补一次：拖入路径后 0.7 秒内就关窗口的极端情况。
window.addEventListener('beforeunload', flushSettings);

// ===== 菜单栏 =====
// 菜单项只描述「叫什么、什么时候可用、点了做什么」；实际动作一律转交给页面上
// 已有的按钮，避免同一功能出现两套实现、两处维护。
//
// 结构约定（刻意保持的约束）：只有一层。没有子菜单、没有折叠分组、没有“更多…”，
// 需要分组就用分隔线。这样任何一项都能一次点击到达，鼠标不用走“之”字。
const MENUS = {
  file: {
    label: '文件',
    items: [
      { text: '选择压缩源…', kbd: 'Ctrl+O', cmd: 'pickCompressSrc', mode: 'compress' },
      { text: '选择压缩输出…', kbd: 'Ctrl+Shift+O', cmd: 'pickCompressDst', mode: 'compress' },
      { text: '选择整理源…', kbd: 'Ctrl+O', cmd: 'pickSorterSrc', mode: 'sorter' },
      { text: '选择整理输出…', kbd: 'Ctrl+Shift+O', cmd: 'pickSorterDst', mode: 'sorter' },
      { sep: true },
      { text: () => (currentMode === 'sorter' ? '开始整理' : '开始压缩'), kbd: 'Ctrl+Enter', cmd: 'startCurrent' },
      { text: '打开输出目录', kbd: 'Ctrl+E', cmd: 'openOut' },
      { text: '打开数据目录', cmd: 'openDataDir' },
      { sep: true },
      { text: '退出', kbd: 'Alt+F4', cmd: 'quitApp' }
    ]
  },
  edit: {
    label: '编辑',
    items: [
      { text: () => (currentMode === 'sorter' ? '全选照片' : '全选筛选'), kbd: 'Ctrl+A', cmd: 'selectAll' },
      { text: '全不选', cmd: 'selectNone' },
      { text: '仅选重复项', cmd: 'selectDup', mode: 'sorter' },
      { text: '仅选非重复项', cmd: 'selectNonDup', mode: 'sorter' },
      { sep: true },
      { text: '撤销上次整理', cmd: 'undoOrganize', mode: 'sorter' },
      { text: '删除重复项…', cmd: 'deleteDup', mode: 'sorter' }
    ]
  },
  view: {
    label: '视图',
    items: [
      { text: '整理照片', kbd: 'Ctrl+1', cmd: 'modeSorter', check: () => currentMode === 'sorter' },
      { text: '压缩图片', kbd: 'Ctrl+2', cmd: 'modeCompress', check: () => currentMode === 'compress' },
      { sep: true },
      // 「显示灯箱」管的是网格这块区域在不在；「查看大图」管的是打开当前灯箱里的大图。
      // 以前只有后者，还叫「灯箱预览」，两件事被混成一个开关。
      { text: '显示灯箱', cmd: 'toggleLightbox', check: () => lightboxEnabled() },
      { text: '查看大图', kbd: 'Ctrl+P', cmd: 'preview' },
      { text: '运行记录', kbd: 'Ctrl+L', cmd: 'toggleLog', check: () => logExpanded() },
      { sep: true },
      { text: '重新扫描', kbd: 'F5', cmd: 'rescan' }
    ]
  },
  // 压缩参数整块收进这个二级菜单：预设直接切，筛选与画质各组点进去展开成浮层。
  // 以前参数常驻在灯箱左侧，灯箱只剩半幅；现在灯箱在两种模式下都是整幅。
  params: {
    label: '压缩参数',
    wide: true,
    items: [
      { text: '预设：极限', cmd: 'preset:extreme', check: () => activePreset() === 'extreme' },
      { text: '预设：标准', cmd: 'preset:standard', check: () => activePreset() === 'standard' },
      { text: '预设：高质量', cmd: 'preset:high', check: () => activePreset() === 'high' },
      { text: '预设：原尺寸', cmd: 'preset:resize', check: () => activePreset() === 'resize' },
      { sep: true },
      { text: '图片与格式', cmd: 'param:image', note: () => paramBrief('image') },
      { text: '视频', cmd: 'param:video', note: () => paramBrief('video') },
      { text: '原始信息', cmd: 'param:meta', note: () => paramBrief('meta') },
      { sep: true },
      { text: '媒体类型', cmd: 'param:media', note: () => paramBrief('media') },
      { text: '体积门槛', cmd: 'param:size', note: () => paramBrief('size') },
      { text: '文件修改日期', cmd: 'param:date', note: () => paramBrief('date') },
      { text: '文件名', cmd: 'param:name', note: () => paramBrief('name') },
      { text: '排除规则', cmd: 'param:exclude', note: () => paramBrief('exclude') },
      { sep: true },
      { text: '全部参数…', cmd: 'param:all' }
    ]
  },
  // 设置四类收进「工具 / 帮助」。它们原来平铺在菜单栏上，和菜单长得一样却不是菜单；
  // 更要紧的是设置卡片一打开，遮罩（z-index 90）就盖住了菜单栏（z-index 40），
  // 卡片里那句"换一类就到菜单栏上点另一项"点不到，点上去只会把设置关掉。
  // 现在两条路都能换页：菜单里点、或者用卡片左侧的导航。
  tools: {
    label: '工具',
    items: [
      { text: '常规设置…', kbd: 'Ctrl+,', cmd: 'settingsGeneral' },
      { text: '外部程序…', cmd: 'settingsTools' },
      { text: '存储与缓存…', cmd: 'settingsStorage' },
      { sep: true },
      { text: '打开数据目录', cmd: 'openDataDir' }
    ]
  },
  help: {
    label: '帮助',
    items: [
      { text: '关于与快捷键…', cmd: 'settingsAbout' }
    ]
  }
};

const menuPop = document.getElementById('menuPop');
let openMenuKey = '';

// ===== 压缩参数浮层 =====
// 入口有三处：菜单栏「压缩参数」里点某一组、登记条的「本次」摘要、登记条的「调整参数…」。
// 浮层不遮罩——改筛选时清单会重列，右边的灯箱就是结果本身，遮住它等于闭着眼调参。
const paramsPop = document.getElementById('paramsPop');
let paramsOpen = false;

function activePreset() {
  const c = document.querySelector('.preset-chip.active');
  return c ? c.dataset.preset : '';
}

// 菜单里每一组右侧的当前值：不用点开就能看出这次按什么规则跑。
function paramBrief(key) {
  const v = id => { const e = document.getElementById(id); return e ? e.value : ''; };
  const on = id => { const e = document.getElementById(id); return !!(e && e.checked); };
  switch (key) {
    case 'image': {
      const maxDim = parseInt(v('maxSlider'), 10) || 0;
      return v('ratioSlider') + '% · 质量 ' + v('qualitySlider') + (maxDim ? ' · 边 ' + maxDim : '') +
        (v('imageFormat') ? ' · ' + v('imageFormat') : '');
    }
    case 'video': {
      const vmax = parseInt(v('videoMaxSlider'), 10) || 0;
      return 'CRF ' + v('crfSlider') + (vmax ? ' · 边 ' + vmax : '') + (on('chkAudioCopy') ? ' · 音频直拷' : '');
    }
    case 'meta':
      if (on('chkKeepShootInfo') && on('chkKeepFileTimes')) return '全保留';
      if (on('chkKeepShootInfo')) return '仅 EXIF';
      return on('chkKeepFileTimes') ? '仅文件时间' : '不保留';
    case 'media': {
      const n = document.querySelectorAll('#extGroups .ext-box input:checked').length;
      return n ? n + ' 种' : '未选';
    }
    case 'size': {
      const i = parseFloat(v('imgMinSize')) || 0;
      const vd = parseFloat(v('vidMinSize')) || 0;
      if (!i && !vd) return '不限';
      const bits = [];
      if (i) bits.push('图<' + i + 'MB');
      if (vd) bits.push('视频<' + vd + 'MB');
      return bits.join(' ');
    }
    case 'date': {
      const a = v('dateFrom'), b = v('dateTo');
      return a || b ? (a || '…') + ' ~ ' + (b || '…') : '不限';
    }
    case 'name': return v('namePattern') || '不限';
    case 'exclude': return v('excludeRules') || '默认';
  }
  return '';
}

function paramGroup(key) {
  return paramsPop ? paramsPop.querySelector('.pgroup[data-pgroup="' + key + '"]') : null;
}

function setGroupOpen(g, open) {
  if (!g) return;
  g.classList.toggle('collapsed', !open);
  const head = g.querySelector('.pgroup-head');
  if (!head) return;
  head.setAttribute('aria-expanded', open ? 'true' : 'false');
  const chev = head.querySelector('.pgroup-chev');
  if (chev) chev.textContent = open ? '▾' : '▸';
}

function positionParams() {
  const anchor = document.querySelector('.menu-btn[data-menu="params"]') || document.getElementById('btnOpenParams');
  if (!anchor || !paramsPop) return;
  const r = anchor.getBoundingClientRect();
  const w = paramsPop.offsetWidth;
  const left = Math.min(Math.round(r.left), Math.max(8, window.innerWidth - w - 8));
  paramsPop.style.left = left + 'px';
  paramsPop.style.top = Math.round(r.bottom + 3) + 'px';
}

// groupKey 为空 = 全部展开；否则只展开那一组并把焦点交给它。
function openParams(groupKey) {
  if (!paramsPop) return;
  hideMenu();
  paramsPop.classList.remove('hidden');
  paramsOpen = true;
  paramsPop.querySelectorAll('.pgroup').forEach(g => {
    setGroupOpen(g, !groupKey || g.dataset.pgroup === groupKey);
  });
  positionParams();
  const scroller = document.getElementById('paramsScroll');
  const target = groupKey ? paramGroup(groupKey) : null;
  if (scroller) scroller.scrollTop = target ? Math.max(0, target.offsetTop - scroller.offsetTop - 8) : 0;
  if (target) {
    const head = target.querySelector('.pgroup-head');
    if (head) head.focus();
  }
}

function closeParams() {
  if (!paramsOpen) return;
  paramsOpen = false;
  paramsPop.classList.add('hidden');
}

function toggleParams() {
  if (paramsOpen) closeParams();
  else openParams('');
}

if (paramsPop) {
  paramsPop.querySelectorAll('.pgroup').forEach(g => {
    const head = g.querySelector('.pgroup-head');
    if (head && !head.querySelector('.pgroup-chev')) {
      const chev = document.createElement('span');
      chev.className = 'pgroup-chev';
      chev.textContent = '▸';
      chev.setAttribute('aria-hidden', 'true');
      head.appendChild(chev);
    }
    setGroupOpen(g, false);   // 默认全收起：浮层高度由打开的那一组决定
    if (head) head.addEventListener('click', () => {
      setGroupOpen(g, g.classList.contains('collapsed'));
      positionParams();
    });
  });
  // 浮层内的点击不冒泡，「点外部关闭」才不会被自己的控件误触发。
  paramsPop.addEventListener('click', e => e.stopPropagation());
}
const btnOpenParams = document.getElementById('btnOpenParams');
if (btnOpenParams) btnOpenParams.addEventListener('click', e => { e.stopPropagation(); toggleParams(); });
const sumBtn = document.getElementById('paramSummary');
if (sumBtn) sumBtn.addEventListener('click', e => { e.stopPropagation(); toggleParams(); });

document.addEventListener('click', e => {
  if (!paramsOpen) return;
  const t = e.target;
  if (t && t.closest && (t.closest('#paramsPop') || t.closest('.menu-btn[data-menu="params"]') ||
      t.closest('#btnOpenParams') || t.closest('#paramSummary'))) return;
  closeParams();
});
window.addEventListener('resize', () => closeParams());
// Esc 只关浮层，不穿透到灯箱大图。
document.addEventListener('keydown', e => {
  if (!paramsOpen || e.key !== 'Escape') return;
  e.preventDefault(); e.stopImmediatePropagation(); closeParams();
}, true);

function menuItemEnabled(it) {
  return !it.mode || it.mode === currentMode;
}

function menuItemText(it) {
  return typeof it.text === 'function' ? it.text() : it.text;
}

function logExpanded() {
  const sec = document.querySelector('.log-section');
  return !!(sec && !sec.classList.contains('collapsed'));
}

function runCommand(cmd) {
  const click = id => {
    const el = document.getElementById(id);
    if (el) el.click();
  };
  switch (cmd) {
    case 'pickCompressSrc': click('btnBrowseSrcDir'); break;
    case 'pickCompressDst': click('btnBrowseCompressDst'); break;
    case 'pickSorterSrc': click('btnSorterBrowse'); break;
    case 'pickSorterDst': click('btnSorterBrowseDst'); break;
    case 'openOut': click('btnOpenOut'); break;
    case 'openDataDir': window.openDataDir(); break;
    case 'openSettings': openSettings('general'); break;
    case 'settingsGeneral': openSettings('general'); break;
    case 'settingsTools': openSettings('tools'); break;
    case 'settingsStorage': openSettings('storage'); break;
    case 'settingsAbout': openSettings('about'); break;
    case 'quitApp': window.quitApp(); break;
    // 「全选 / 全不选」按模式走各自的按钮：整理是勾照片，压缩是勾媒体类型。
    case 'selectAll': click(currentMode === 'sorter' ? 'btnSelectAll' : 'btnSelectAllFilter'); break;
    case 'selectNone': click(currentMode === 'sorter' ? 'btnSelectNone' : 'btnSelectNoneFilter'); break;
    case 'selectDup': click('btnSelectDup'); break;
    case 'selectNonDup': click('btnSelectNonDup'); break;
    case 'undoOrganize': click('btnUndoOrganize'); break;
    case 'deleteDup': click('btnDeleteDup'); break;
    case 'startCurrent': click(currentMode === 'sorter' ? 'btnOrganize' : 'btnStart'); break;
    case 'preview': openPreviewFromMenu(); break;
    case 'toggleLightbox': click('chkLightbox'); break;
    case 'modeSorter': switchMode('sorter'); break;
    case 'modeCompress': switchMode('compress'); break;
    case 'toggleLog': click('btnToggleLog'); break;
    case 'rescan':
      if (currentMode === 'sorter') click('btnScan');
      else scheduleCompressScan(0);
      break;
    // 压缩参数：预设直接切换，某一组则展开浮层并只展开那一组。
    default:
      if (cmd.indexOf('preset:') === 0) { applyPreset(cmd.slice(7)); break; }
      if (cmd.indexOf('param:') === 0) {
        const key = cmd.slice(6);
        openParams(key === 'all' ? '' : key);
      }
  }
}

function showMenu(key) {
  const def = MENUS[key];
  if (!def) return;
  openMenuKey = key;
  menuPop.textContent = '';
  menuPop.classList.toggle('wide', !!def.wide);
  def.items.forEach(it => {
    if (it.sep) {
      const sep = document.createElement('div');
      sep.className = 'menu-sep';
      sep.setAttribute('role', 'separator');
      menuPop.appendChild(sep);
      return;
    }
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'menu-item';
    b.setAttribute('role', 'menuitem');
    // 勾选位始终占位：同一份菜单里带勾和不带勾的条目文字要能对齐。
    const check = document.createElement('span');
    check.className = 'menu-check';
    if (it.check && it.check()) {
      check.textContent = '✓';
      b.setAttribute('aria-checked', 'true');
    }
    b.appendChild(check);
    const text = document.createElement('span');
    text.className = 'menu-text';
    text.textContent = menuItemText(it);
    b.appendChild(text);
    if (it.kbd) {
      const k = document.createElement('span');
      k.className = 'menu-kbd';
      k.textContent = it.kbd;
      b.appendChild(k);
    } else if (it.note) {
      // 右侧跟一句当前值（压缩参数菜单用）：不点开也知道这一组现在是什么设置。
      const n = document.createElement('span');
      n.className = 'menu-kbd menu-note';
      n.textContent = typeof it.note === 'function' ? it.note() : it.note;
      b.appendChild(n);
    }
    if (!menuItemEnabled(it)) b.disabled = true;
    b.addEventListener('click', ev => {
      ev.stopPropagation();
      // 收起菜单后把焦点交还给菜单栏上那一项：下拉里的按钮马上就不可见了，
      // 焦点留在那里等于丢焦点，后面按回车会乱按。
      const anchor = document.querySelector('.menu-btn[data-menu="' + key + '"]');
      hideMenu();
      if (anchor) anchor.focus();
      runCommand(it.cmd);
    });
    menuPop.appendChild(b);
  });

  const anchor = document.querySelector('.menu-btn[data-menu="' + key + '"]');
  const r = anchor.getBoundingClientRect();
  menuPop.classList.remove('hidden');
  // 先显示再量宽度，才能把贴右边界的菜单挪回来。
  const w = menuPop.offsetWidth;
  const left = Math.min(Math.round(r.left), Math.max(8, window.innerWidth - w - 8));
  menuPop.style.left = left + 'px';
  menuPop.style.top = Math.round(r.bottom) + 'px';

  document.querySelectorAll('.menu-btn').forEach(b => {
    const on = b === anchor;
    b.classList.toggle('open', on);
    b.setAttribute('aria-expanded', on ? 'true' : 'false');
  });
  const first = menuPop.querySelector('.menu-item:not(:disabled)');
  if (first) first.focus();
}

function hideMenu() {
  openMenuKey = '';
  menuPop.classList.add('hidden');
  document.querySelectorAll('.menu-btn').forEach(b => {
    b.classList.remove('open');
    b.setAttribute('aria-expanded', 'false');
  });
}

document.querySelectorAll('.menu-btn').forEach(btn => {
  btn.addEventListener('click', e => {
    e.stopPropagation();
    const key = btn.dataset.menu;
    if (!key) return;
    if (openMenuKey === key) hideMenu();
    else showMenu(key);
  });
  // 已有菜单展开时，滑过其它标题直接切换（Windows 菜单的肌肉记忆）。
  btn.addEventListener('mouseenter', () => {
    if (!openMenuKey) return;
    if (btn.dataset.menu && openMenuKey !== btn.dataset.menu) showMenu(btn.dataset.menu);
  });
});

document.addEventListener('click', e => {
  if (!openMenuKey) return;
  if (e.target.closest('.menubar') || e.target.closest('.menu-pop')) return;
  hideMenu();
});
window.addEventListener('resize', () => { if (openMenuKey) hideMenu(); });

// 菜单打开时的键盘操作。capture 阶段拦下，避免同一次 Esc 又被灯箱接到。
document.addEventListener('keydown', e => {
  const active = document.activeElement;
  const onBar = !!(active && active.classList && active.classList.contains('menu-btn'));
  if (!openMenuKey) {
    // 焦点停在直接项（常规 / 外部程序 / 存储 / 关于）上时只接左右键，
    // 其余按键交给默认行为——回车就是原生 click。
    if (!onBar || (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft')) return;
  }
  const items = Array.from(menuPop.querySelectorAll('.menu-item:not(:disabled)'));
  const idx = items.indexOf(active);
  if (e.key === 'Escape') {
    e.preventDefault(); e.stopImmediatePropagation(); hideMenu(); return;
  }
  if (e.key === 'ArrowDown') {
    if (!items.length) return;
    e.preventDefault(); e.stopImmediatePropagation();
    items[(idx + 1) % items.length].focus(); return;
  }
  if (e.key === 'ArrowUp') {
    if (!items.length) return;
    e.preventDefault(); e.stopImmediatePropagation();
    items[(idx - 1 + items.length) % items.length].focus(); return;
  }
  if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
    e.preventDefault(); e.stopImmediatePropagation();
    // 左右键走整排菜单栏：下拉项照旧展开，直接项只挪焦点，回车才打开。
    // 「压缩参数」在整理模式下是隐藏的，不能把焦点挪到看不见的按钮上。
    const btns = Array.from(document.querySelectorAll('.menu-btn')).filter(b => b.offsetParent !== null);
    const anchorBtn = openMenuKey
      ? document.querySelector('.menu-btn[data-menu="' + openMenuKey + '"]')
      : active;
    const cur = btns.indexOf(anchorBtn);
    const step = e.key === 'ArrowRight' ? 1 : -1;
    const next = btns[(cur + step + btns.length) % btns.length];
    if (next.dataset.menu) {
      showMenu(next.dataset.menu);
    } else {
      hideMenu();
      next.focus();
    }
  }
}, true);

// Alt：展开「文件」，与 Windows 程序的菜单栏习惯一致。
document.addEventListener('keydown', e => {
  if (e.key !== 'Alt' || e.ctrlKey || e.shiftKey || e.metaKey || e.repeat) return;
  if (openMenuKey || dialogOpen()) return;
  e.preventDefault();
  showMenu('file');
}, true);

// ===== 设置 =====
// 入口在菜单栏的「工具 / 帮助」里；卡片自带左导航，两条路都能换页。
const SETTINGS_TITLES = { general: '常规', tools: '外部程序', storage: '存储', about: '关于' };

let lastSettingsPane = 'general';
let settingsOpener = null;

function openSettings(pane, opener) {
  hideMenu();
  lastSettingsPane = pane || 'general';
  settingsOpener = opener || document.activeElement;
  const ov = document.getElementById('settingsOverlay');
  ov.classList.remove('hidden');
  selectSettingsPane(lastSettingsPane);
  loadStorageInfo();
  loadAboutInfo();
  const nav = document.querySelector('.settings-nav-btn[data-pane="' + lastSettingsPane + '"]');
  if (nav) nav.focus();
}

function closeSettings() {
  document.getElementById('settingsOverlay').classList.add('hidden');
  // 关掉就退回打开它的那个控件：否则焦点掉到页面里，下一个回车会按到别的按钮。
  if (settingsOpener && document.body.contains(settingsOpener)) settingsOpener.focus();
  settingsOpener = null;
}

function settingsOpen() {
  const ov = document.getElementById('settingsOverlay');
  return !!ov && !ov.classList.contains('hidden');
}

function selectSettingsPane(name) {
  lastSettingsPane = name;
  document.querySelectorAll('.settings-pane').forEach(p => {
    p.classList.toggle('active', p.dataset.pane === name);
  });
  document.querySelectorAll('.settings-nav-btn').forEach(b => {
    b.classList.toggle('active', b.dataset.pane === name);
  });
  const title = document.getElementById('settingsTitle');
  if (title) title.textContent = SETTINGS_TITLES[name] || '常规';
  // 换一类是换一页，页码从顶上重新读起。
  const body = document.querySelector('.settings-body');
  if (body) body.scrollTop = 0;
}

document.querySelectorAll('.settings-nav-btn').forEach(btn => {
  btn.addEventListener('click', () => selectSettingsPane(btn.dataset.pane));
  // 上下键在分类之间走，和菜单栏的键盘习惯一致。
  btn.addEventListener('keydown', e => {
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    e.preventDefault();
    const all = Array.from(document.querySelectorAll('.settings-nav-btn'));
    const i = all.indexOf(btn);
    const next = all[(i + (e.key === 'ArrowDown' ? 1 : -1) + all.length) % all.length];
    next.focus();
    selectSettingsPane(next.dataset.pane);
  });
});

async function loadStorageInfo() {
  const pathEl = document.getElementById('cachePath');
  const sizeEl = document.getElementById('cacheSize');
  const setEl = document.getElementById('settingsPath');
  try {
    const raw = await window.getCacheInfo();
    const info = JSON.parse(raw || '{}');
    pathEl.textContent = info.dir || '—';
    if (setEl) setEl.textContent = info.settings || '—';
    sizeEl.textContent = info.files ? (info.files + ' 个文件 · ' + fmtBytes(info.bytes)) : '空';
  } catch (e) {
    pathEl.textContent = sizeEl.textContent = '读取失败';
  }
}

async function loadAboutInfo() {
  try {
    const raw = await window.getAppInfo();
    const info = JSON.parse(raw || '{}');
    document.getElementById('aboutVersion').textContent = info.version || '—';
    document.getElementById('aboutBuild').textContent = info.build || '—';
  } catch (e) {
    document.getElementById('aboutVersion').textContent = '—';
  }
}

document.getElementById('btnSettingsClose').addEventListener('click', closeSettings);
document.getElementById('settingsOverlay').addEventListener('click', e => {
  if (e.target.id === 'settingsOverlay') closeSettings();
});
document.getElementById('btnCleanCache').addEventListener('click', async () => {
  const btn = document.getElementById('btnCleanCache');
  btn.disabled = true;
  try {
    const msg = await window.cleanCache();
    appendLog(msg || '缓存已清空', 'info');
    await loadStorageInfo();
  } catch (e) {
    appendLog('清空缓存失败：' + e, 'error');
  } finally {
    btn.disabled = false;
  }
});
document.getElementById('btnOpenDataDir').addEventListener('click', () => window.openDataDir());

// 设置打开时吞掉键盘：Esc 关闭，其余快捷键不穿透到背后的灯箱与主界面。
document.addEventListener('keydown', e => {
  if (!settingsOpen()) return;
  if (e.key === 'Escape') {
    e.preventDefault(); e.stopImmediatePropagation(); closeSettings();
  }
}, true);

// 全局快捷键：只在菜单、设置、确认框都没打开时生效。
document.addEventListener('keydown', e => {
  if (openMenuKey || dialogOpen() || settingsOpen()) return;
  const tag = (e.target && e.target.tagName) || '';
  const inField = tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT';
  const ctrl = e.ctrlKey || e.metaKey;

  if (ctrl && e.key === ',') { e.preventDefault(); openSettings('general'); return; }
  if (ctrl && e.key === '1') { e.preventDefault(); switchMode('sorter'); return; }
  if (ctrl && e.key === '2') { e.preventDefault(); switchMode('compress'); return; }
  if (ctrl && (e.key === 'l' || e.key === 'L')) {
    e.preventDefault(); document.getElementById('btnToggleLog').click(); return;
  }
  if (ctrl && (e.key === 'e' || e.key === 'E')) {
    e.preventDefault(); document.getElementById('btnOpenOut').click(); return;
  }
  // Ctrl+P：当前模式打开灯箱（整理看已扫照片，压缩看本次会处理的图片）。
  if (ctrl && (e.key === 'p' || e.key === 'P')) {
    e.preventDefault();
    runCommand('preview');
    return;
  }
  if (ctrl && (e.key === 'o' || e.key === 'O')) {
    e.preventDefault();
    const dst = e.shiftKey;
    const id = currentMode === 'compress'
      ? (dst ? 'btnBrowseCompressDst' : 'btnBrowseSrcDir')
      : (dst ? 'btnSorterBrowseDst' : 'btnSorterBrowse');
    document.getElementById(id).click();
    return;
  }
  if (e.key === 'F5' && !inField) {
    e.preventDefault();
    // 两种模式都是「重新列出灯箱」：整理重扫源，压缩按当前筛选重列清单。
    if (currentMode === 'sorter') document.getElementById('btnScan').click();
    else scheduleCompressScan(0);
    return;
  }
  if (ctrl && (e.key === 'a' || e.key === 'A') && !inField) {
    e.preventDefault();
    runCommand('selectAll');
  }
});

// ===== 快捷键 =====
// Ctrl/Cmd+Enter：按当前模式开始（预检仍会弹确认，误触不会直接跑）。
// 灯箱大图里：←/↑ 上一张，→/↓ 或空格 下一张，+/- 缩放，0 复位，L 实况，Esc 关闭。
document.addEventListener('keydown', e => {
  // 确认框盖在上面时，翻页/缩放这些键都不该穿透到灯箱。
  if (dialogOpen()) return;
  const overlay = document.getElementById('previewOverlay');
  const previewOpen = overlay && !overlay.classList.contains('hidden');
  if (previewOpen) {
    // 实况正在播放时，空格留给“播放/暂停”，否则按用户直觉当作“下一张”。
    const video = document.getElementById('previewVideo');
    const livePlaying = video && !video.hidden;
    if (e.key === 'Escape') { e.preventDefault(); closePreview(); return; }
    if (e.key === ' ' || e.key === 'Spacebar') {
      e.preventDefault();
      if (livePlaying) { if (video.paused) video.play().catch(() => {}); else video.pause(); }
      else stepPreview(1);
      return;
    }
    if (e.key === 'ArrowRight' || e.key === 'ArrowDown' || e.key === 'PageDown') {
      e.preventDefault(); stepPreview(1); return;
    }
    if (e.key === 'ArrowLeft' || e.key === 'ArrowUp' || e.key === 'PageUp') {
      e.preventDefault(); stepPreview(-1); return;
    }
    if (e.key === '+' || e.key === '=') { e.preventDefault(); zoomCenter(1.25); return; }
    if (e.key === '-' || e.key === '_') { e.preventDefault(); zoomCenter(1 / 1.25); return; }
    if (e.key === '0') { e.preventDefault(); resetZoom(); return; }
    if (e.key === 'l' || e.key === 'L') { e.preventDefault(); playLive(); return; }
    return;
  }
  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
    const id = currentMode === 'compress' ? 'btnStart' : 'btnOrganize';
    if (document.getElementById(id).dataset.running === 'true') return;
    e.preventDefault();
    if (currentMode === 'compress') startCompress();
    else startOrganize();
    return;
  }
  // 网格翻页：PageUp / PageDown 以前只在灯箱里生效，在灯箱里按反而会滚页面。
  const tag = (e.target && e.target.tagName) || '';
  const inField = tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT';
  if (!inField && (e.key === 'PageUp' || e.key === 'PageDown')) {
    if (!photoItems.length) return;
    e.preventDefault();
    gotoPage(e.key === 'PageUp' ? photoPage : photoPage + 2);
  }
});

// ===== 初始化 =====
// 只初始化一次：即使将来注入时机变化导致 appInit 被再次触发也不会重复设置。
if (!window.__archivePrepInitialized) {
  window.__archivePrepInitialized = true;
  window.appInit();
}