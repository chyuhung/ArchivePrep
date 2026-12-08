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
  document.getElementById('btnQueue').classList.toggle('hidden', mode !== 'compress');
  document.getElementById('btnOrganize').classList.toggle('hidden', mode !== 'sorter');
  applyModeAvailability();
  syncDstAvailability();
  if (mode === 'sorter') {
    // 灯箱刚显示出来才有尺寸，等一帧再按实际能放下的格数重排。
    requestAnimationFrame(() => relayoutGrid());
  }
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
  if (p) document.getElementById('compressDst').value = p;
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
  if (skipped > 0) {
    appendLog('未选中视频：未检测到可用的 ffmpeg（到「依赖工具」页指定后可用）', 'warn');
  }
});
document.getElementById('btnSelectNoneFilter').addEventListener('click', () => {
  document.querySelectorAll('#extGroups .ext-box input').forEach(cb => { cb.checked = false; });
  refreshExtGroups();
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
  if (sizeErr) { alert(sizeErr); return; }

  if (document.getElementById('chkPreflight').checked) {
    preflightBusy = true;
    try {
      const raw = await window.planCompression(JSON.stringify(cfg));
      const plan = raw ? JSON.parse(raw) : null;
      if (!plan) {
        appendLog('预检不可用，直接开始', 'warn');
      } else if (plan.error) {
        alert('参数错误：' + plan.error);
        return;
      } else if (plan.files === 0) {
        alert('没有符合条件的文件，未开始。\n' + (plan.warnings || []).join('\n'));
        return;
      } else if (!confirm(formatPlan(plan))) {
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

document.getElementById('btnQueue').addEventListener('click', () => {
  if (taskQueue.length) {
    appendLog('已清空队列（' + taskQueue.length + ' 项）', 'info');
    taskQueue = [];
    updateQueueBadge();
    return;
  }
  const cfg = collectConfig();
  const err = sizeRangeError(cfg);
  if (err) { alert(err); return; }
  taskQueue.push({ cfg: cfg, label: queueLabel(cfg) });
  appendLog('已加入队列：' + queueLabel(cfg) + '（点「开始压缩」后依次执行）', 'info');
  updateQueueBadge();
});

// Go 侧任务收尾统一回调这里：先决定要不要接着跑队列，再决定要不要弹窗。
window.onCompressDone = function (errMsg) {
  if (errMsg) appendLog('任务结束：' + errMsg, errMsg === '已取消' ? 'warn' : 'error');
  else appendLog('全部处理完成', 'success');
  if (taskQueue.length) {
    const next = taskQueue.shift();
    updateQueueBadge();
    appendLog('队列：开始下一项 ' + next.label, 'info');
    window.startWithConfig(JSON.stringify(next.cfg));
    return;
  }
  if (errMsg) alert('任务结束：' + errMsg);
  else alert('全部处理完成。');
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
let photoItems = [];        // 全部扫描结果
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
});

// 整理输出：与压缩输出各存一份，互不覆盖。
document.getElementById('btnSorterBrowseDst').addEventListener('click', async () => {
  const p = await window.browseDst();
  if (p) document.getElementById('sorterDst').value = p;
});
document.getElementById('btnClearSorterDst').addEventListener('click', () => {
  document.getElementById('sorterDst').value = '';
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
      date.textContent = '待修复日期';
      date.title = '没有可用的拍摄/文件日期，整理后会放进「待修复日期」目录';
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
  // 首次渲染时字体/折叠区可能还没定稿，量到的可用高度偏小，灯箱会只铺两行
  // 就留下大片空桌。等布局稳定后再量一次；页大小没变就不重画，不会抖动。
  clearTimeout(gridSettleTimer);
  gridSettleTimer = setTimeout(() => {
    if (currentMode !== 'sorter' || photoItems.length === 0) return;
    const next = measureGrid();
    if (next && next !== pageSize) relayoutGrid();
  }, 120);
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
  const selectedCount = Object.keys(photoSelection).length;
  // 把“勾选里有多少是重复项”直接写出来：删除按钮只处理这些，
  // 否则用户会以为它是“删掉当前所有重复项”。
  const dupSelected = photoItems.filter(it => it.isDuplicate && photoSelection[it.path]).length;
  document.getElementById('pageLabel').textContent =
    '已选 ' + selectedCount + ' 张' + (dupSelected ? '（其中重复 ' + dupSelected + ' 张）' : '');
  const del = document.getElementById('btnDeleteDup');
  if (del) del.title = '把已勾选的 ' + dupSelected + ' 张重复项移入 Windows 回收站（可还原）';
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
  if (paths.length === 0) { alert('请先勾选要整理的照片。'); return; }
  const dest = document.getElementById('sorterDst').value.trim();
  if (!dest) { alert('请先在上方“整理输出”选择输出目录。'); return; }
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
  if (picked.length === 0) { alert('勾选的照片已不在当前列表中，请重新扫描。'); return; }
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
    ? '源文件保留在原处；完成后可用「撤销上次整理」回收本次副本。确认开始？'
    : '移动后这些文件将从源目录消失；完成后可用「撤销上次整理」搬回。确认开始？');
  if (!confirm(lines.join('\n'))) return;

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
    alert(totalDup > 0
      ? '当前没有勾选任何重复项。可点「仅选重复」一次选中全部 ' + totalDup + ' 张，再删除。'
      : '当前扫描结果里没有重复项。');
    return;
  }
  if (!confirm('将把已勾选的 ' + toDelete.length + ' 张重复项移入 Windows 回收站。\n'
    + '每组保留的那一张不会被删；其他已勾选的非重复照片也不受影响。\n'
    + '需要时可从回收站还原。确认？')) return;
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
  if (!dest) { alert('撤销需要先在上方「整理输出」里填归档目录。'); return; }
  if (!confirm('将撤销「' + dest + '」的上一次整理：\n'
    + '· 移动模式：把照片搬回原位置（原位置已有同名文件时跳过，绝不覆盖）\n'
    + '· 复制模式：把上次生成的副本移入回收站（大小已变的副本会跳过，源文件不受影响）\n\n'
    + '确认？')) return;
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
  el.textContent = previewIndex >= 0 ? (previewIndex + 1) + ' / ' + photoItems.length : '';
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
  const it = photoItems[previewIndex];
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

function previewPhoto(it) {
  previewIndex = photoItems.findIndex(x => x.path === it.path);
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

  let tries = 0;
  const tick = async () => {
    if (token !== previewToken) return;
    let url = '';
    try { url = (await window.getLargeThumb(it.path)) || ''; } catch (e) { url = ''; }
    if (token !== previewToken) return; // 期间又打开了别的照片
    if (url) {
      img.src = url;
      if (status) status.classList.add('idle');
    } else if (tries++ < 40) {
      setTimeout(tick, 250);
    } else if (status) {
      status.textContent = '没有可用的预览';
    }
  };
  tick();
}

function closePreview() {
  previewToken++;
  previewIndex = -1;
  stopLive();
  resetZoom();
  const v = document.getElementById('previewVideo');
  if (v) v.removeAttribute('src');
  document.getElementById('previewOverlay').classList.add('hidden');
}

// 灯箱里直接翻上一张/下一张；到头就停住（不循环，避免看串）。
function updatePreviewNav() {
  const prev = document.getElementById('btnPreviewPrev');
  const next = document.getElementById('btnPreviewNext');
  if (!prev || !next) return;
  prev.disabled = previewIndex <= 0;
  next.disabled = previewIndex < 0 || previewIndex >= photoItems.length - 1;
}

function stepPreview(delta) {
  if (previewIndex < 0) return;
  const next = previewIndex + delta;
  if (next < 0 || next >= photoItems.length) return;
  previewPhoto(photoItems[next]);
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
  return lines.join('\n');
};

// ===== 快捷键 =====
// Ctrl/Cmd+Enter：按当前模式开始（预检仍会弹确认，误触不会直接跑）。
// 灯箱大图里：←/↑ 上一张，→/↓ 或空格 下一张，+/- 缩放，0 复位，L 实况，Esc 关闭。
document.addEventListener('keydown', e => {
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
  }
});

// ===== 初始化 =====
// 只初始化一次：即使将来注入时机变化导致 appInit 被再次触发也不会重复设置。
if (!window.__archivePrepInitialized) {
  window.__archivePrepInitialized = true;
  window.appInit();
}