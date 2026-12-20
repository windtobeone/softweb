// SoftWeb Admin Sync Catalog Browser, Selection & Batch Operations Module

let lastCatalogCacheData = null;
let lastCatalogCacheKey = '';

async function loadSyncTab() {
  await refreshSourceFiltersUI();
  await loadSyncStatus();
  await loadSyncCatalog(1);
  startProgressPolling();
}

async function refreshSourceFiltersUI() {
  try {
    const res = await fetchAPI('/api/v1/admin/config');
    const c = res?.data;
    if (!c || !c.sources) return;

    const select = document.getElementById('syncSourceFilter');
    const currentVal = select ? select.value : '';
    if (select) {
      select.innerHTML = '<option value="">全部已启用源</option>';
      if (c.sources.soft360?.enabled) select.innerHTML += '<option value="360_soft">360软件宝库 (360Soft)</option>';
      if (c.sources.qq_soft?.enabled) select.innerHTML += '<option value="qq_soft">腾讯官方源 (QQSoft)</option>';
      if (c.sources.winget?.enabled) select.innerHTML += '<option value="winget">Winget (官方)</option>';
      if (c.sources.brew_cask?.enabled) select.innerHTML += '<option value="brew_cask">Homebrew Cask</option>';
      select.value = currentVal;
    }

    const sourceGrid = document.getElementById('catalogModalSourceGrid');
    if (sourceGrid && c.sources) {
      const cardDefs = [
        { enabled: c.sources.soft360?.enabled, src: '360', title: '360 软件宝库', desc: '~3,900 款精选软件 (国内高速直链)', badgeClass: 'badge-success', badgeText: 'Windows' },
        { enabled: c.sources.qq_soft?.enabled, src: 'qq', title: '腾讯软件中心', desc: '~1,500 款官方软件 (带 Token 官方直源)', badgeClass: 'badge-success', badgeText: 'Windows' },
        { enabled: c.sources.winget?.enabled, src: 'winget', title: 'Winget 微软源', desc: 'Windows 官方包管理器源 (~4,000+款)', badgeClass: 'badge-primary', badgeText: 'Win / 微软' },
        { enabled: c.sources.brew_cask?.enabled, src: 'brew_cask', title: 'Homebrew Cask', desc: 'macOS 官方包管理软件源 (~5,000+款)', badgeClass: 'badge-warning', badgeText: 'macOS' }
      ];
      sourceGrid.innerHTML = cardDefs.filter(d => d.enabled).map(d => `
        <div class="catalog-src-card flex items-center justify-between" data-source="${d.src}">
          <input type="checkbox" name="modalCatalogSources" value="${d.src}" style="display: none;">
          <div class="flex items-center gap-3">
            <div class="src-breathing-dot idle" id="dot-${d.src}"></div>
            <div>
              <div class="font-bold text-xs">${d.title}</div>
              <div class="text-xs text-muted" style="font-size: 0.7rem;">${d.desc}</div>
            </div>
          </div>
          <span class="badge ${d.badgeClass} text-xs" style="font-size: 0.65rem;">${d.badgeText}</span>
        </div>
      `).join('');
      updateCatalogModalSourceCardStyle();
    }
  } catch (err) {
    console.warn('Failed to refresh source filter UI:', err);
  }
}

async function loadSyncStatus() {
  try {
    const subRes = await fetchAPI('/api/v1/admin/sync/subscriptions');
    subscribedMap.clear();
    const subs = subRes?.data || [];
    subs.forEach(s => subscribedMap.set(s.software_id, s));

    const subCountEl = document.getElementById('syncSubscribedCount');
    if (subCountEl) subCountEl.innerText = `${subs.length} 款`;
  } catch (err) {
    console.warn('Failed to load sync status:', err);
  }
}

function toggleOnlyActiveTasksFilter() {
  syncFilterMode = (syncFilterMode === 'active') ? 'all' : 'active';
  clearAllSyncSelections();
  refreshSyncDashboardHeaderAndBadges();
  switchTab('sync');
  loadSyncCatalog(1);
}

function toggleOnlyFailedTasksFilter() {
  syncFilterMode = (syncFilterMode === 'failed') ? 'all' : 'failed';
  clearAllSyncSelections();
  refreshSyncDashboardHeaderAndBadges();
  switchTab('sync');
  loadSyncCatalog(1);
}

function clearSyncTaskFilters() {
  syncFilterMode = 'all';
  clearAllSyncSelections();
  refreshSyncDashboardHeaderAndBadges();
  loadSyncCatalog(syncCurrentPage || 1);
}

function handleFloatingSyncWidgetClick() {
  switchTab('sync');
  if (syncFilterMode !== 'all') {
    clearSyncTaskFilters();
    return;
  }
  const allTasks = Array.from(syncProgressMap.values()).filter(t => t && t.stage !== 'canceled');
  const activeRunningTasks = allTasks.filter(t => t.stage === 'downloading' || t.stage === 'prepare' || t.stage === 'verifying' || t.stage === 'paused' || t.stage === 'connecting' || t.stage === 'queued');
  const failedTasks = allTasks.filter(t => t.stage === 'failed');

  if (activeRunningTasks.length > 0) {
    toggleOnlyActiveTasksFilter();
  } else if (failedTasks.length > 0) {
    toggleOnlyFailedTasksFilter();
  } else {
    toggleOnlyActiveTasksFilter();
  }
}

async function pauseAllActiveTasks() {
  const tasks = Array.from(syncProgressMap.values()).filter(t => t && (t.stage === 'downloading' || t.stage === 'prepare' || t.stage === 'connecting' || t.stage === 'queued'));
  if (tasks.length === 0) return;
  for (const t of tasks) {
    await pauseSyncTask(t.software_id);
  }
}

async function resumeAllActiveTasks() {
  const tasks = Array.from(syncProgressMap.values()).filter(t => t && t.stage === 'paused');
  if (tasks.length === 0) return;
  for (const t of tasks) {
    await resumeSyncTask(t.software_id);
  }
}

function formatCatalogSoftwareName(item) {
  let name = (item.name || '').trim();
  if (!name || name === 'CN' || name === 'x64' || name === 'x86' || name === '1') {
    if (item.id === '360soft.1') {
      return '360安全卫士';
    }
    const parts = (item.id || '').split('.');
    if (parts.length >= 2) {
      name = parts.slice(1).join(' ');
    }
  }
  return name;
}

function getPlatformArchBadge(item) {
  const id = (item.id || '').toLowerCase();
  const name = (item.name || '').toLowerCase();
  const os = (item.os || '').toLowerCase();
  const source = (item.source || '').toLowerCase();

  if (os.includes('mac') || source === 'brew_cask') {
    if (id.endsWith('-arm64') || id.includes('arm64') || name.includes('apple silicon') || name.includes('m系列')) {
      return '<span class="badge badge-purple" style="font-size: 0.72rem; padding: 2px 7px;">🍏 Mac (Apple M)</span>';
    }
    if (id.endsWith('-intel') || id.includes('intel') || (name.includes('intel') && !name.includes('apple'))) {
      return '<span class="badge badge-gray" style="font-size: 0.72rem; padding: 2px 7px;">🍏 Mac (Intel)</span>';
    }
    return '<span class="badge badge-purple" style="font-size: 0.72rem; padding: 2px 7px; display: inline-block; max-width: 100%;">🍏 Mac 通用 (M/Intel)</span>';
  }

  if (id.endsWith('.x86') || id.includes('win32') || id.includes('_32') || name.includes('32位') || id.includes('x86')) {
    return '<span class="badge badge-secondary" style="font-size: 0.72rem; padding: 2px 7px;">Win 32位 (x86)</span>';
  }
  if (id.endsWith('.arm64') || id.includes('arm64') || name.includes('arm64')) {
    return '<span class="badge badge-primary" style="background:#7c3aed;color:#fff;font-size: 0.72rem; padding: 2px 7px;">Win ARM64</span>';
  }
  if (id.includes('xp') || name.includes('xp') || id.includes('win7')) {
    return '<span class="badge badge-warning" style="font-size: 0.72rem; padding: 2px 7px;">Win XP/7 专版</span>';
  }
  return '<span class="badge badge-info" style="font-size: 0.72rem; padding: 2px 7px;">Win x64 (64位)</span>';
}

function getCatalogPackageSizeBadge(item) {
  if (item.downloaded_size) {
    return `<span class="badge badge-success" title="局域网本地已缓存物理安装包">${appleIcon('check', 10)}<span>${escapeHtml(item.downloaded_size)}</span></span>`;
  }
  if (item.upstream_size) {
    return `<span class="text-xs text-muted font-mono" title="官方声明安装包体积">${escapeHtml(item.upstream_size)}</span>`;
  }
  return `<span class="text-xs text-muted" style="opacity: 0.65;">待同步</span>`;
}

function renderSyncCatalogRow(tbody, item) {
  const isSubscribed = subscribedMap.has(item.id);
  const isDownloaded = Boolean(item.downloaded_size);
  const tr = document.createElement('tr');
  tr.style.height = '52px';

  const srcMeta = SOURCE_META[(item.source || '').toLowerCase()];
  const sourceBadge = srcMeta
    ? `<span class="badge ${srcMeta.badgeClass}">${escapeHtml(srcMeta.label)}</span>`
    : `<span class="badge badge-gray">${escapeHtml(item.source || 'Winget')}</span>`;

  const domId = `sync-action-${sanitizeSoftwareDomId(item.id)}`;
  const displayName = formatCatalogSoftwareName(item);
  const archBadge = getPlatformArchBadge(item);
  const sizeBadge = getCatalogPackageSizeBadge(item);

  let matchTagHtml = '';
  if (item.match_reason) {
    matchTagHtml = `<div class="mt-1"><span class="badge badge-warning text-xs" style="font-weight:normal;padding:2px 6px;font-size:0.72rem;">匹配: ${escapeHtml(item.match_reason)}</span></div>`;
  }

  const isChecked = selectedSyncSoftwareIds.has(item.id);

  tr.innerHTML = `
    <td style="width: 48px; text-align: center;">
      <input type="checkbox" class="sync-row-checkbox" value="${escapeHtml(item.id)}" ${isChecked ? 'checked' : ''}>
    </td>
    <td style="overflow: hidden; text-overflow: ellipsis;">
      <div class="font-bold text-sm leading-tight truncate" title="${escapeHtml(displayName)}">${escapeHtml(displayName)}</div>
      <div class="text-xs text-muted font-mono truncate" style="margin-top: 2px;" title="${escapeHtml(item.id)}">${escapeHtml(item.id)}</div>
      ${matchTagHtml}
    </td>
    <td style="width: 175px; text-align: center; overflow: hidden; padding: 6px 4px;">${archBadge}</td>
    <td style="width: 135px; text-align: center; overflow: hidden; text-overflow: ellipsis;">
      <div><span class="font-mono text-xs font-semibold">${escapeHtml(item.latest_version || '-')}</span></div>
      <div style="margin-top: 2px;">${sizeBadge}</div>
    </td>
    <td style="width: 110px; text-align: center; overflow: hidden; text-overflow: ellipsis;">${sourceBadge}</td>
    <td style="width: 310px; text-align: right; vertical-align: middle; overflow: hidden;" id="${domId}" data-dom-type="${isDownloaded ? 'success' : 'idle'}" data-subscribed="${String(isSubscribed)}" data-downloaded="${String(isDownloaded)}">
      <div class="sync-action-cell-box">
        <div class="flex items-center justify-end gap-1.5">
          ${buildSyncSubBtnHtml(item.id, isSubscribed)}
          ${buildSyncIdleActionHtml(item.id, isDownloaded)}
        </div>
      </div>
    </td>
  `;
  tbody.appendChild(tr);

  if (syncProgressMap.has(item.id)) {
    renderRowActionOrProgress(item.id, syncProgressMap.get(item.id));
  }
}

function debounceLoadSyncCatalog() {
  if (syncDebounceTimer) clearTimeout(syncDebounceTimer);
  syncDebounceTimer = setTimeout(() => {
    loadSyncCatalog(1);
  }, 350);
}

function getSyncTableAnchorRowHtml() {
  return '<tr style="height:0; visibility:collapse; border:none; padding:0; line-height:0; font-size:0;"><td style="width:48px; height:0; padding:0; border:none;"></td><td style="height:0; padding:0; border:none;"></td><td style="width:175px; height:0; padding:0; border:none;"></td><td style="width:135px; height:0; padding:0; border:none;"></td><td style="width:110px; height:0; padding:0; border:none;"></td><td style="width:310px; height:0; padding:0; border:none;"></td></tr>';
}

function renderSyncCatalogEmptyRowHtml(keyword, os, source) {
  if (!keyword && !os && !source) {
    return getSyncTableAnchorRowHtml() + '<tr><td colspan="6" class="text-center py-8 text-muted"><div>暂无官方大盘软件目录数据</div><button type="button" class="btn btn-primary btn-sm mt-3" data-config-sub="sources">⚙️ 前往「官方数据源」抓取目录 ➔</button></td></tr>';
  }
  return getSyncTableAnchorRowHtml() + '<tr><td colspan="6" class="text-center py-6 text-muted">暂无匹配的软件元数据</td></tr>';
}

function inferSyncTaskMeta(task) {
  const swId = task.software_id || '';
  const swIdLower = swId.toLowerCase();
  let taskOS = task.os || '';
  let taskArch = task.arch || '';
  let taskSource = task.source || '';

  if (!taskSource) {
    if (swIdLower.startsWith('qqsoft.')) { taskSource = 'qq_soft'; taskOS = 'Windows'; taskArch = taskArch || 'x64'; }
    else if (swIdLower.startsWith('360soft.')) { taskSource = '360_soft'; taskOS = 'Windows'; taskArch = taskArch || 'x64'; }
    else if (swIdLower.includes('.') && !swIdLower.includes('-')) { taskSource = 'winget'; taskOS = 'Windows'; taskArch = taskArch || 'x64'; }
    else { taskSource = 'brew_cask'; taskOS = 'macOS'; taskArch = taskArch || 'Apple Silicon / Intel'; }
  }
  return { os: taskOS || 'Windows', arch: taskArch || 'x64', source: taskSource || 'qq_soft' };
}

function renderFilteredSyncTasksView(allTasks, mode, keyword, os, source, tbody) {
  const filteredTasks = allTasks.filter(task => {
    const swId = (task.software_id || '').toLowerCase();
    const swName = (task.software_name || '').toLowerCase();
    const meta = inferSyncTaskMeta(task);
    const taskOS = meta.os.toLowerCase();
    const taskSource = meta.source.toLowerCase();

    const matchKey = !keyword || swId.includes(keyword) || swName.includes(keyword);
    const matchOS = !os || taskOS === os.toLowerCase() || (os === 'Windows' && taskOS.includes('win')) || (os === 'macOS' && taskOS.includes('mac'));
    const matchSrc = !source || taskSource === source.toLowerCase();
    return matchKey && matchOS && matchSrc;
  });

  const isFailed = mode === 'failed';
  const pageInfo = document.getElementById('syncCatalogPaginationInfo');
  if (pageInfo) {
    if (filteredTasks.length === allTasks.length) {
      pageInfo.innerText = isFailed
        ? `当前聚合展示 ${allTasks.length} 款同步失败的软件`
        : `当前聚合展示 ${allTasks.length} 款正在同步中的软件`;
    } else {
      pageInfo.innerText = isFailed
        ? `筛选出 ${filteredTasks.length} 款任务（共 ${allTasks.length} 款失败）`
        : `筛选出 ${filteredTasks.length} 款任务（共 ${allTasks.length} 款正在同步）`;
    }
  }
  const pageNumEl = document.getElementById('syncCatalogPageNum');
  if (pageNumEl) pageNumEl.innerText = '1 / 1';
  const prevBtn = document.getElementById('syncCatalogPrevBtn');
  const nextBtn = document.getElementById('syncCatalogNextBtn');
  if (prevBtn) prevBtn.disabled = true;
  if (nextBtn) nextBtn.disabled = true;

  if (!tbody) return;
  tbody.style.opacity = '1';
  tbody.style.pointerEvents = 'auto';

  if (filteredTasks.length === 0) {
    const emptyMsg = isFailed
      ? (allTasks.length === 0 ? '当前暂无同步失败的软件任务' : '未找到符合筛选条件的失败任务')
      : (allTasks.length === 0 ? '当前暂无进行中的软件同步下载任务' : '未找到符合筛选条件的同步任务');
    tbody.innerHTML = `
      ${getSyncTableAnchorRowHtml()}
      <tr>
        <td colspan="6" class="text-center py-12 text-muted">
          <div class="text-3xl mb-2">🎉</div>
          <div class="font-bold text-sm">${emptyMsg}</div>
          <div class="text-xs text-muted mt-2">
            <button type="button" class="btn btn-primary btn-sm mt-2" data-action="clear-sync-filters">返回全量大盘 ➔</button>
          </div>
        </td>
      </tr>
    `;
    return;
  }

  tbody.innerHTML = '';
  filteredTasks.forEach(task => {
    const meta = inferSyncTaskMeta(task);
    const item = {
      id: task.software_id,
      name: task.software_name || task.software_id,
      os: meta.os,
      arch: meta.arch,
      latest_version: task.version || '最新版',
      downloaded_size: isFailed ? '' : (task.downloaded_str || (task.downloaded_bytes > 0 ? formatBytes(task.downloaded_bytes) : '')),
      upstream_size: isFailed ? '' : (task.total_str || (task.total_bytes > 0 ? formatBytes(task.total_bytes) : '')),
      source: meta.source
    };
    renderSyncCatalogRow(tbody, item);
  });
  updateSelectedSyncCount();
}

function updateSyncCatalogPaginationUI(page, total) {
  syncTotalCount = total;
  const totalCountEl = document.getElementById('syncCatalogTotalCount');
  if (totalCountEl) totalCountEl.innerText = `${syncTotalCount.toLocaleString()} 款`;

  const pageInfo = document.getElementById('syncCatalogPaginationInfo');
  const startIdx = syncTotalCount === 0 ? 0 : (page - 1) * syncPageSize + 1;
  const endIdx = Math.min(page * syncPageSize, syncTotalCount);
  if (pageInfo) pageInfo.innerText = `显示第 ${startIdx} 至 ${endIdx} 条，共 ${syncTotalCount.toLocaleString()} 款`;

  const pageNumEl = document.getElementById('syncCatalogPageNum');
  if (pageNumEl) pageNumEl.innerText = `${page} / ${Math.max(1, Math.ceil(syncTotalCount / syncPageSize))}`;

  document.getElementById('syncCatalogPrevBtn').disabled = page <= 1;
  document.getElementById('syncCatalogNextBtn').disabled = page >= Math.ceil(syncTotalCount / syncPageSize);
}

async function loadSyncCatalog(page = 1, silent = false) {
  syncCurrentPage = page;
  const tbody = document.getElementById('adminSyncCatalogTableBody');
  const keyword = document.getElementById('syncSearchKeyword')?.value.trim().toLowerCase() || '';
  const os = document.getElementById('syncOSFilter')?.value || '';
  const source = document.getElementById('syncSourceFilter')?.value || '';

  if (syncFilterMode === 'active') {
    const allActiveTasks = Array.from(syncProgressMap.values()).filter(t => t && t.stage !== 'canceled' && t.stage !== 'failed');
    renderFilteredSyncTasksView(allActiveTasks, 'active', keyword, os, source, tbody);
    return;
  }

  if (syncFilterMode === 'failed') {
    const allFailedTasks = Array.from(syncProgressMap.values()).filter(t => t && t.stage === 'failed');
    renderFilteredSyncTasksView(allFailedTasks, 'failed', keyword, os, source, tbody);
    return;
  }

  const cacheKey = `${keyword}_${os}_${source}_${page}_${syncPageSize}`;
  const hasValidCache = lastCatalogCacheData && lastCatalogCacheKey === cacheKey;

  if (!silent && hasValidCache) {
    const list = lastCatalogCacheData.list || [];
    updateSyncCatalogPaginationUI(page, lastCatalogCacheData.total || 0);
    if (tbody) {
      tbody.style.opacity = '1';
      tbody.style.pointerEvents = 'auto';
      tbody.innerHTML = '';
      if (list.length === 0) {
        tbody.innerHTML = renderSyncCatalogEmptyRowHtml(keyword, os, source);
      } else {
        list.forEach(item => renderSyncCatalogRow(tbody, item));
      }
    }
    updateSelectedSyncCount();
  } else if (!silent && tbody && tbody.children.length === 0) {
    tbody.innerHTML = getSyncTableAnchorRowHtml() + '<tr><td colspan="6" class="text-center py-6 text-muted">⏳ 正在载入大盘数据...</td></tr>';
  }

  const reqSeq = ++syncCatalogReqSeq;
  try {
    const url = `/api/v1/admin/sync/catalog?keyword=${encodeURIComponent(keyword)}&os=${encodeURIComponent(os)}&source=${encodeURIComponent(source)}&page=${page}&page_size=${syncPageSize}`;
    const res = await fetchAPI(url);
    if (reqSeq !== syncCatalogReqSeq || syncFilterMode !== 'all') return;
    const list = res?.data?.list || [];
    lastCatalogCacheKey = cacheKey;
    lastCatalogCacheData = res?.data || { list: [], total: 0 };

    updateSyncCatalogPaginationUI(page, res?.data?.total || 0);

    if (!tbody) return;
    tbody.style.opacity = '1';
    tbody.style.pointerEvents = 'auto';
    tbody.innerHTML = '';

    if (list.length === 0) {
      tbody.innerHTML = renderSyncCatalogEmptyRowHtml(keyword, os, source);
      updateSelectedSyncCount();
      return;
    }

    list.forEach(item => renderSyncCatalogRow(tbody, item));
    syncProgressMap.forEach((task, swId) => {
      if (task && task.stage !== 'canceled') {
        renderRowActionOrProgress(swId, task);
      }
    });
    updateSelectedSyncCount();
  } catch (err) {
    if (reqSeq !== syncCatalogReqSeq) return;
    if (!silent && tbody) {
      tbody.innerHTML = getSyncTableAnchorRowHtml() + `<tr><td colspan="6" class="text-center py-4 text-danger">加载失败: ${escapeHtml(err.message)}</td></tr>`;
    }
  }
}

function handleSyncRowCheckboxChange(cb) {
  if (cb.checked) {
    selectedSyncSoftwareIds.add(cb.value);
  } else {
    selectedSyncSoftwareIds.delete(cb.value);
  }
  updateSelectedSyncCount();
}

function toggleAllSyncCheckboxes(master) {
  const checkboxes = document.querySelectorAll('.sync-row-checkbox');
  checkboxes.forEach(cb => {
    cb.checked = master.checked;
    if (master.checked) {
      selectedSyncSoftwareIds.add(cb.value);
    } else {
      selectedSyncSoftwareIds.delete(cb.value);
    }
  });
  updateSelectedSyncCount();
}

function updateSelectedSyncCount() {
  const count = selectedSyncSoftwareIds.size;
  const countSpan = document.getElementById('selectedSyncCount');
  if (countSpan) countSpan.innerText = count;

  const checkboxes = Array.from(document.querySelectorAll('.sync-row-checkbox'));
  const master = document.getElementById('syncMasterCheckbox');
  if (master) {
    master.checked = checkboxes.length > 0 && checkboxes.every(cb => cb.checked);
  }

  const defaultGroup = document.getElementById('syncDefaultActionsGroup');
  const batchGroup = document.getElementById('syncBatchActionsGroup');
  const batchCatalogBtns = document.getElementById('batchCatalogButtons');
  const batchActiveBtns = document.getElementById('batchActiveTasksButtons');
  const batchFailedBtns = document.getElementById('batchFailedTasksButtons');

  if (count > 0) {
    if (defaultGroup) defaultGroup.style.display = 'none';
    if (batchGroup) batchGroup.style.display = 'flex';
    if (batchCatalogBtns) batchCatalogBtns.style.display = syncFilterMode === 'all' ? 'inline-flex' : 'none';
    if (batchActiveBtns) batchActiveBtns.style.display = syncFilterMode === 'active' ? 'inline-flex' : 'none';
    if (batchFailedBtns) batchFailedBtns.style.display = syncFilterMode === 'failed' ? 'inline-flex' : 'none';
  } else {
    if (defaultGroup) defaultGroup.style.display = 'flex';
    if (batchGroup) batchGroup.style.display = 'none';
  }
}

function clearAllSyncSelections() {
  selectedSyncSoftwareIds.clear();
  document.querySelectorAll('.sync-row-checkbox').forEach(cb => { cb.checked = false; });
  const master = document.getElementById('syncMasterCheckbox');
  if (master) master.checked = false;
  updateSelectedSyncCount();
}

async function batchPauseSelectedSync() {
  const ids = Array.from(selectedSyncSoftwareIds);
  if (ids.length === 0) return;
  for (const id of ids) await pauseSyncTask(id);
}

async function batchResumeSelectedSync() {
  const ids = Array.from(selectedSyncSoftwareIds);
  if (ids.length === 0) return;
  for (const id of ids) await resumeSyncTask(id);
}

async function batchCancelSelectedSync() {
  const ids = Array.from(selectedSyncSoftwareIds);
  if (ids.length === 0) return;
  ids.forEach(id => {
    syncProgressMap.delete(id);
    optimisticLocks.set(id, { stage: null, expiresAt: Date.now() + 3000 });
    renderRowActionOrProgress(id, null);
  });
  clearAllSyncSelections();
  for (const id of ids) await cancelSyncTask(id);
  if (syncFilterMode !== 'all') await loadSyncCatalog(1);
}

async function retryAllFailedSyncTasks() {
  const allFailed = Array.from(syncProgressMap.values()).filter(t => t && t.stage === 'failed');
  if (allFailed.length === 0) {
    showToast('当前暂无失败任务', 'info');
    return;
  }
  const ids = allFailed.map(t => t.software_id);
  try {
    await fetchAPI('/api/v1/admin/sync/trigger', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ target_software_ids: ids })
    });
    syncFilterMode = 'active';
    loadSyncCatalog(1);
  } catch (err) {
    showToast(err.message, 'warning');
  }
}

async function clearAllFailedSyncTasks() {
  const allFailed = Array.from(syncProgressMap.values()).filter(t => t && t.stage === 'failed');
  if (allFailed.length === 0) return;
  for (const t of allFailed) {
    syncProgressMap.delete(t.software_id);
    optimisticLocks.set(t.software_id, { stage: null, expiresAt: Date.now() + 2000 });
    fetchAPI('/api/v1/admin/sync/cancel', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ software_id: t.software_id })
    }).catch(() => {});
  }
  showToast(`已清空 ${allFailed.length} 条失败记录`, 'info');
  clearSyncTaskFilters();
}

async function batchRetrySelectedFailed() {
  const ids = Array.from(selectedSyncSoftwareIds);
  if (ids.length === 0) return;
  try {
    await fetchAPI('/api/v1/admin/sync/trigger', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ target_software_ids: ids })
    });
    clearAllSyncSelections();
    syncFilterMode = 'active';
    loadSyncCatalog(1);
  } catch (err) {
    showToast(err.message, 'warning');
  }
}

async function batchClearSelectedFailed() {
  const ids = Array.from(selectedSyncSoftwareIds);
  if (ids.length === 0) return;
  for (const id of ids) {
    syncProgressMap.delete(id);
    optimisticLocks.set(id, { stage: null, expiresAt: Date.now() + 2000 });
    fetchAPI('/api/v1/admin/sync/cancel', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ software_id: id })
    }).catch(() => {});
  }
  showToast(`已清理 ${ids.length} 条失败记录`, 'info');
  clearAllSyncSelections();
  loadSyncCatalog(1);
}

async function batchTriggerSelectedSync() {
  const ids = Array.from(selectedSyncSoftwareIds);
  if (ids.length === 0) {
    showToast('请先勾选需要批量同步的软件', 'warning');
    return;
  }

  ids.forEach(id => {
    syncProgressMap.set(id, { software_id: id, stage: 'prepare', percent: 0 });
    optimisticLocks.set(id, { stage: 'prepare', expiresAt: Date.now() + 3000 });
    renderRowActionOrProgress(id, syncProgressMap.get(id));
  });

  startProgressPolling();

  try {
    await fetchAPI('/api/v1/admin/sync/trigger', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ target_software_ids: ids })
    });
  } catch (err) {
    showToast(err.message, 'warning');
  }

  clearAllSyncSelections();
}

async function batchSubscribeSelectedSync() {
  const ids = Array.from(selectedSyncSoftwareIds);
  if (ids.length === 0) {
    showToast('请先勾选需要批量订阅的软件', 'warning');
    return;
  }

  let successCount = 0;
  for (const id of ids) {
    try {
      await fetchAPI('/api/v1/admin/sync/subscribe', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ software_id: id, category_id: 1, keep_versions: 0 })
      });
      successCount++;
    } catch (_) {}
  }

  showToast(`已成功批量订阅 ${successCount} 款软件！`, 'success');
  clearAllSyncSelections();
  await loadSyncStatus();
  await loadSyncCatalog(syncCurrentPage);
}

function changeSyncPage(delta) {
  const maxPage = Math.max(1, Math.ceil(syncTotalCount / syncPageSize));
  const newPage = syncCurrentPage + delta;
  if (newPage >= 1 && newPage <= maxPage) {
    loadSyncCatalog(newPage);
  }
}

async function toggleSyncSubscription(softwareId, subscribe) {
  try {
    if (subscribe) {
      await fetchAPI('/api/v1/admin/sync/subscribe', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ software_id: softwareId, category_id: 1, keep_versions: 0 })
      });
    } else {
      await fetchAPI('/api/v1/admin/sync/unsubscribe', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ software_id: softwareId })
      });
    }

    await loadSyncStatus();
    await loadSyncCatalog(syncCurrentPage, true);
  } catch (err) {
    showToast(err.message, 'error');
  }
}

async function triggerManualSync(targetId = '') {
  try {
    if (targetId) {
      syncProgressMap.set(targetId, {
        software_id: targetId,
        stage: 'prepare',
        percent: 10,
        customTip: '⏳ 正在连接官网 CDN...'
      });
      optimisticLocks.set(targetId, { stage: 'prepare', expiresAt: Date.now() + 1500 });
      renderRowActionOrProgress(targetId, syncProgressMap.get(targetId));
    }

    startProgressPolling(true);

    const body = targetId ? { target_software_ids: [targetId] } : { target_software_ids: [] };
    const res = await fetchAPI('/api/v1/admin/sync/trigger', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body)
    });

    if (!targetId) {
      showToast(res.msg || '同步任务已成功触发并在后台执行！', 'success');
    }
  } catch (err) {
    if (targetId) {
      optimisticLocks.delete(targetId);
      syncProgressMap.delete(targetId);
      renderRowActionOrProgress(targetId, null);
    }
    showToast(err.message, 'warning');
  }
}

