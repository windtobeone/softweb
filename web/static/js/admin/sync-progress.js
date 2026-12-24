// SoftWeb Admin Sync Progress Polling, Inline Progress Bar, Task Controls & FAB Module

let syncCurrentPage = 1;
const syncPageSize = 15;
let syncTotalCount = 0;
let syncDebounceTimer = null;
let subscribedMap = new Map();
let syncProgressMap = new Map();
let syncProgressPollTimer = null;

const optimisticLocks = new Map(); // softwareId -> { stage, expiresAt }
const completedRefreshSeen = new Set();
let hasCompletedInitialSyncPoll = false;
let quietPostSyncRefreshTimer = null;

let currentViewingErrorTask = null;
let syncFilterMode = 'all'; // 'all' | 'active' | 'failed'
const selectedSyncSoftwareIds = new Set();

function formatBytes(bytes) {
  if (!bytes || bytes <= 0) return '0 B';
  const k = 1024;
  const sizes = ['B', 'KB', 'MB', 'GB'];
  const i = Math.floor(Math.log(bytes) / Math.log(k));
  return (bytes / Math.pow(k, i)).toFixed(1) + ' ' + sizes[i];
}

function sanitizeSoftwareDomId(id) {
  return (id || '').replace(/[^a-zA-Z0-9_-]/g, '_');
}

function scheduleQuietPostSyncRefresh() {
  lastCatalogCacheKey = '';
  lastCatalogCacheData = null;
  if (quietPostSyncRefreshTimer) {
    clearTimeout(quietPostSyncRefreshTimer);
  }
  quietPostSyncRefreshTimer = setTimeout(async () => {
    quietPostSyncRefreshTimer = null;
    try {
      refreshSyncDashboardHeaderAndBadges();
      if (syncFilterMode === 'all') {
        await loadSyncCatalog(syncCurrentPage, true);
      }
      await Promise.all([
        loadAdminSoftwares(),
        loadAdminPackages()
      ]);
    } catch (_) {}
  }, 800);
}

function startProgressPolling(forceHighSpeed = true) {
  if (forceHighSpeed && syncProgressPollTimer) {
    clearInterval(syncProgressPollTimer);
    syncProgressPollTimer = null;
  }
  if (!syncProgressPollTimer) {
    syncProgressPollTimer = setInterval(pollSyncProgress, 500);
  }
  pollSyncProgress();
}

async function pollSyncProgress() {
  try {
    const res = await fetchAPI('/api/v1/admin/sync/progress');
    const tasks = res?.data || [];

    const activeIds = new Set();
    let hasActiveTasks = false;
    let newlyCompletedDetected = false;

    tasks.forEach(t => {
      activeIds.add(t.software_id);

      if (optimisticLocks.has(t.software_id)) {
        const lock = optimisticLocks.get(t.software_id);
        if (Date.now() < lock.expiresAt) {
          if (lock.stage === 'prepare' && (t.stage === 'paused' || t.stage === 'canceled')) {
            return;
          }
          if (lock.stage === 'paused' && (t.stage === 'downloading' || t.stage === 'prepare')) {
            return;
          }
          if (lock.stage === null) {
            syncProgressMap.delete(t.software_id);
            renderRowActionOrProgress(t.software_id, null);
            return;
          }
        } else {
          optimisticLocks.delete(t.software_id);
        }
      }

      syncProgressMap.set(t.software_id, t);
      if (t.stage === 'prepare' || t.stage === 'downloading' || t.stage === 'verifying' || t.stage === 'connecting' || t.stage === 'queued') {
        hasActiveTasks = true;
        completedRefreshSeen.delete(t.software_id);
      } else if (t.stage === 'success') {
        if (!completedRefreshSeen.has(t.software_id)) {
          completedRefreshSeen.add(t.software_id);
          if (hasCompletedInitialSyncPoll) {
            newlyCompletedDetected = true;
          }
        }
      }
      renderRowActionOrProgress(t.software_id, t);
    });
    hasCompletedInitialSyncPoll = true;
    if (newlyCompletedDetected) {
      scheduleQuietPostSyncRefresh();
    }

    syncProgressMap.forEach((val, id) => {
      if (!activeIds.has(id)) {
        if (optimisticLocks.has(id)) {
          const lock = optimisticLocks.get(id);
          if (Date.now() < lock.expiresAt && lock.stage === 'prepare') {
            hasActiveTasks = true;
            return;
          }
        }
        syncProgressMap.delete(id);
        renderRowActionOrProgress(id, null);
      }
    });

    refreshSyncDashboardHeaderAndBadges();

    if (syncFilterMode !== 'all') {
      const allTracked = Array.from(syncProgressMap.values()).filter(t => t && t.stage !== 'canceled');
      const activeRunningTasks = allTracked.filter(t => t.stage === 'downloading' || t.stage === 'prepare' || t.stage === 'verifying' || t.stage === 'paused' || t.stage === 'connecting' || t.stage === 'queued');
      const failedTasks = allTracked.filter(t => t.stage === 'failed');
      const tbody = document.getElementById('adminSyncCatalogTableBody');
      const renderedRows = Array.from(document.querySelectorAll('.sync-row-checkbox'));
      const renderedIds = new Set(renderedRows.map(cb => cb.value));
      const targetList = syncFilterMode === 'active' ? activeRunningTasks : failedTasks;
      const currentTargetIds = targetList.map(t => t.software_id);
      const needsRefresh = currentTargetIds.some(id => !renderedIds.has(id)) ||
                           Array.from(renderedIds).some(id => !currentTargetIds.includes(id));
      if (needsRefresh && !tbody?.querySelector('.py-12')) {
        loadSyncCatalog(1);
      }
    }

    if (!hasActiveTasks && tasks.length === 0 && syncProgressPollTimer) {
      clearInterval(syncProgressPollTimer);
      syncProgressPollTimer = setInterval(pollSyncProgress, 2000);
    }
  } catch (err) {
    // silent polling error
  }
}

function buildSyncSubBtnHtml(softwareId, isSubscribed) {
  const safeId = escapeHtml(softwareId);
  if (isSubscribed) {
    return `<button type="button" class="btn btn-secondary btn-pill btn-sm" data-sync-action="unsub" data-software-id="${safeId}" style="background: rgba(255, 149, 0, 0.12); border-color: rgba(255, 149, 0, 0.32); color: #c25e00;" title="已加入每日定时自动更新计划，点击取消订阅">${appleIcon('pin', 12)}<span>已订阅</span></button>`;
  }
  return `<button type="button" class="btn btn-secondary btn-pill btn-sm" data-sync-action="sub" data-software-id="${safeId}" title="点击加入每日定时自动更新计划">${appleIcon('pin', 12)}<span>订阅</span></button>`;
}

function buildSyncIdleActionHtml(softwareId, isDownloaded) {
  const safeId = escapeHtml(softwareId);
  if (isDownloaded) {
    return `<span class="badge badge-success">${appleIcon('check', 11)}<span>已上架</span></span>
            <button type="button" class="btn btn-secondary btn-pill btn-sm" title="强制重新校验与下载最新安装包" data-sync-action="trigger" data-software-id="${safeId}">${appleIcon('refresh', 12)}<span>重同步</span></button>`;
  }
  return `<button type="button" class="btn btn-tinted btn-pill btn-sm" title="立即下载并上架到本地分发库" data-sync-action="trigger" data-software-id="${safeId}">${appleIcon('download', 12)}<span>下载</span></button>`;
}

function formatCompactBytes(bytes) {
  const n = Number(bytes) || 0;
  if (n <= 0) return '0M';
  const KB = 1024;
  const MB = 1024 * KB;
  const GB = 1024 * MB;
  if (n >= GB) return `${(n / GB).toFixed(1)}G`;
  if (n >= MB) return `${(n / MB).toFixed(1)}M`;
  if (n >= KB) return `${Math.round(n / KB)}K`;
  return `${n}B`;
}

function getDualTrackDisplay(sub) {
  const label = sub.label || sub.arch || '-';
  const stage = sub.stage || 'connecting';
  const pctNum = Math.min(100, Math.max(0, Number(sub.percent) || 0));
  const pctStr = `${pctNum.toFixed(1)}%`;

  if (stage === 'success') {
    return {
      label,
      fillClass: 'is-success',
      fillWidth: '100%',
      pctClass: 'is-success',
      pctText: '✓ 完成',
      sizeText: sub.downloaded_bytes > 0 ? formatCompactBytes(sub.downloaded_bytes) : '100%',
      title: `${label}: 已完成`
    };
  }
  if (stage === 'failed') {
    return {
      label,
      fillClass: 'is-failed',
      fillWidth: '100%',
      pctClass: 'is-failed',
      pctText: '✕ 失败',
      sizeText: '异常',
      title: `${label}: ${sub.error_msg || '下载失败'}`
    };
  }
  if (stage === 'verifying') {
    return {
      label,
      fillClass: 'is-verifying',
      fillWidth: '100%',
      pctClass: 'is-paused',
      pctText: '校验中',
      sizeText: '99%',
      title: `${label}: 正在校验 SHA256`
    };
  }
  if (stage === 'paused') {
    const sizeText = sub.total_bytes > 0
      ? `${formatCompactBytes(sub.downloaded_bytes)}/${formatCompactBytes(sub.total_bytes)}`
      : (sub.downloaded_bytes > 0 ? formatCompactBytes(sub.downloaded_bytes) : '已暂停');
    return {
      label,
      fillClass: 'is-paused',
      fillWidth: `${pctNum.toFixed(1)}%`,
      pctClass: 'is-paused',
      pctText: `⏸ ${pctStr}`,
      sizeText,
      title: `${label}: 已暂停 ${pctStr}`
    };
  }
  if (stage === 'prepare' || stage === 'connecting' || stage === 'queued') {
    const statusText = stage === 'queued' ? '排队中' : '连接中';
    const hasPartial = sub.downloaded_bytes > 0 && sub.total_bytes > 0;
    return {
      label,
      fillClass: 'is-connecting',
      fillWidth: hasPartial ? `${pctNum.toFixed(1)}%` : '22%',
      pctClass: '',
      pctText: hasPartial ? pctStr : statusText,
      sizeText: hasPartial ? `${formatCompactBytes(sub.downloaded_bytes)}/${formatCompactBytes(sub.total_bytes)}` : statusText,
      title: `${label}: ${statusText}`
    };
  }

  const sizeText = sub.total_bytes > 0
    ? `${formatCompactBytes(sub.downloaded_bytes)}/${formatCompactBytes(sub.total_bytes)}`
    : (sub.downloaded_bytes > 0 ? `${formatCompactBytes(sub.downloaded_bytes)}/流式` : '连接中');
  return {
    label,
    fillClass: '',
    fillWidth: `${pctNum.toFixed(1)}%`,
    pctClass: '',
    pctText: pctStr,
    sizeText,
    title: `${label}: 下载中 ${pctStr}`
  };
}

function renderDualTrackProgress(container, softwareId, task) {
  const subs = task.sub_tasks.slice(0, 2);
  const safeId = escapeHtml(softwareId);
  const isPaused = task.stage === 'paused';
  const canTogglePause = task.stage === 'downloading' || task.stage === 'paused';

  if (container.dataset.domType === 'progress-dual') {
    const trackEls = container.querySelectorAll('.sync-dual-track');
    const actionBtnEl = container.querySelector('.sync-action-btn');
    if (trackEls.length === subs.length && actionBtnEl) {
      subs.forEach((sub, idx) => {
        const info = getDualTrackDisplay(sub);
        const trackEl = trackEls[idx];
        trackEl.title = info.title;
        const fillEl = trackEl.querySelector('.sync-dual-track-fill');
        const tagEl = trackEl.querySelector('.sync-dual-arch-tag');
        const pctEl = trackEl.querySelector('.sync-dual-pct');
        const sizeEl = trackEl.querySelector('.sync-dual-size');
        if (fillEl) {
          fillEl.style.width = info.fillWidth;
          fillEl.className = `sync-dual-track-fill ${info.fillClass}`.trim();
        }
        if (tagEl) tagEl.textContent = info.label;
        if (pctEl) {
          pctEl.className = `sync-dual-pct ${info.pctClass}`.trim();
          pctEl.textContent = info.pctText;
        }
        if (sizeEl) sizeEl.textContent = info.sizeText;
      });

      if (canTogglePause) {
        actionBtnEl.style.display = '';
        actionBtnEl.className = `btn ${isPaused ? 'btn-primary' : 'btn-secondary'} sync-action-btn sync-dual-btn`;
        actionBtnEl.textContent = isPaused ? '▶️' : '⏸️';
        actionBtnEl.title = isPaused ? '继续双架构断点续传' : '暂停全部架构下载';
        actionBtnEl.dataset.syncAction = isPaused ? 'resume' : 'pause';
        actionBtnEl.dataset.softwareId = softwareId;
      } else {
        actionBtnEl.style.display = 'none';
      }
      return;
    }
  }

  container.dataset.domType = 'progress-dual';
  const tracksHtml = subs.map((sub) => {
    const info = getDualTrackDisplay(sub);
    return `
      <div class="sync-dual-track" title="${escapeHtml(info.title)}">
        <div class="sync-dual-track-fill ${info.fillClass}" style="width: ${info.fillWidth};"></div>
        <div class="sync-dual-track-content font-mono">
          <div class="sync-dual-track-left">
            <span class="sync-dual-arch-tag">${escapeHtml(info.label)}</span>
            <span class="sync-dual-pct ${info.pctClass}">${escapeHtml(info.pctText)}</span>
          </div>
          <span class="sync-dual-size">${escapeHtml(info.sizeText)}</span>
        </div>
      </div>
    `;
  }).join('');

  const toggleBtnStyle = canTogglePause ? '' : 'display:none;';
  const toggleBtnClass = `btn ${isPaused ? 'btn-primary' : 'btn-secondary'} sync-action-btn sync-dual-btn`;
  const toggleBtnAction = isPaused ? 'resume' : 'pause';
  const toggleBtnIcon = isPaused ? '▶️' : '⏸️';
  const toggleBtnTitle = isPaused ? '继续双架构断点续传' : '暂停全部架构下载';

  container.innerHTML = `
    <div class="sync-action-cell-box is-dual-track">
      <div class="sync-dual-pill">
        <div class="sync-dual-tracks">${tracksHtml}</div>
        <div class="sync-dual-actions">
          <button type="button" class="${toggleBtnClass}" style="${toggleBtnStyle}" data-sync-action="${toggleBtnAction}" data-software-id="${safeId}" title="${toggleBtnTitle}">${toggleBtnIcon}</button>
          <button type="button" class="btn btn-secondary sync-dual-btn" data-sync-action="cancel" data-software-id="${safeId}" title="取消并清理所有架构临时分片">⏹️</button>
        </div>
      </div>
    </div>
  `;
}

function renderRowActionOrProgress(softwareId, task) {
  const container = document.getElementById(`sync-action-${sanitizeSoftwareDomId(softwareId)}`);
  if (!container) return;

  const isSubscribed = subscribedMap.has(softwareId);

  if (!task || task.stage === 'canceled') {
    const isDownloaded = Boolean(container.dataset.downloaded === 'true' || container.dataset.downloadedSize);
    const targetDomType = isDownloaded ? 'success' : 'idle';
    if (container.dataset.domType === targetDomType && container.dataset.subscribed === String(isSubscribed)) {
      return;
    }
    container.dataset.domType = targetDomType;
    container.dataset.subscribed = String(isSubscribed);

    container.innerHTML = `
      <div class="sync-action-cell-box">
        <div class="flex items-center justify-end gap-1.5">
          ${buildSyncSubBtnHtml(softwareId, isSubscribed)}
          ${buildSyncIdleActionHtml(softwareId, isDownloaded)}
        </div>
      </div>
    `;
    return;
  }

  if (task.stage === 'success') {
    container.dataset.downloaded = 'true';

    const tr = container.closest('tr');
    if (tr) {
      if (task.version) {
        const verDiv = tr.querySelector('td:nth-child(4) div:first-child');
        if (verDiv) {
          verDiv.innerHTML = `<span class="font-mono text-xs font-semibold">${escapeHtml(task.version)}</span>`;
        }
      }
      if (task.downloaded_bytes > 0) {
        const sizeDiv = tr.querySelector('td:nth-child(4) div:last-child');
        if (sizeDiv) {
          sizeDiv.innerHTML = `<span class="badge badge-success" title="局域网本地已缓存物理安装包">${appleIcon('check', 10)}<span>${formatBytes(task.downloaded_bytes)}</span></span>`;
        }
      }
    }

    if (container.dataset.domType === 'success' && container.dataset.subscribed === String(isSubscribed)) return;
    container.dataset.domType = 'success';
    container.dataset.subscribed = String(isSubscribed);

    container.innerHTML = `
      <div class="sync-action-cell-box">
        <div class="flex items-center justify-end gap-1.5">
          ${buildSyncSubBtnHtml(softwareId, isSubscribed)}
          ${buildSyncIdleActionHtml(softwareId, true)}
        </div>
      </div>
    `;
    return;
  }

  if (task.stage === 'failed') {
    if (container.dataset.domType === 'failed') return;
    container.dataset.domType = 'failed';
    const safeId = escapeHtml(softwareId);
    container.innerHTML = `
      <div class="sync-action-cell-box">
        <div class="flex items-center justify-end gap-1.5">
          <button type="button" class="btn btn-danger-tinted btn-pill btn-sm" data-sync-action="error" data-software-id="${safeId}" title="点击查看完整失败原因">${appleIcon('alert', 12)}<span>失败详情</span></button>
          <button type="button" class="btn btn-tinted btn-pill btn-sm" data-sync-action="trigger" data-software-id="${safeId}" title="重试下载此软件">${appleIcon('refresh', 12)}<span>重试</span></button>
        </div>
      </div>
    `;
    return;
  }

  if (Array.isArray(task.sub_tasks) && task.sub_tasks.length >= 2) {
    renderDualTrackProgress(container, softwareId, task);
    return;
  }

  const percent = Math.min(100, Math.max(0, task.percent || 0)).toFixed(1);
  const dlStr = formatBytes(task.downloaded_bytes);
  const totalStr = task.total_bytes > 0 ? formatBytes(task.total_bytes) : (task.stage === 'paused' ? '已缓存' : '流式');

  if (container.dataset.domType === 'progress') {
    const fillEl = container.querySelector('.sync-inline-progress-fill');
    const textTitleEl = container.querySelector('.sync-text-title');
    const textSizeEl = container.querySelector('.sync-text-size');
    const actionBtnEl = container.querySelector('.sync-action-btn');

    if (fillEl && textTitleEl && textSizeEl && actionBtnEl) {
      if (task.stage === 'prepare' || task.stage === 'connecting' || task.stage === 'queued') {
        const tip = task.customTip || (task.stage === 'queued' ? '⏳ 排队等待槽位...' : '📡 正在连接 CDN...');
        textTitleEl.innerHTML = `<span style="color: var(--color-primary);">${escapeHtml(tip)}</span>`;
        textTitleEl.title = tip;
        textSizeEl.innerText = task.stage === 'queued' ? '排队中' : '连接中';
        fillEl.style.width = '25%';
        fillEl.style.background = 'linear-gradient(90deg, rgba(59, 130, 246, 0.3), rgba(59, 130, 246, 0.6))';
        actionBtnEl.style.display = 'none';
      } else if (task.stage === 'downloading') {
        textTitleEl.innerHTML = `<span style="color: var(--color-primary);">📥 ${percent}%</span>`;
        textTitleEl.title = `下载中 ${percent}%`;
        textSizeEl.innerText = `${dlStr}/${totalStr}`;
        fillEl.style.width = `${percent}%`;
        fillEl.style.background = 'linear-gradient(90deg, rgba(16, 185, 129, 0.3), rgba(16, 185, 129, 0.6))';
        fillEl.className = 'sync-inline-progress-fill';
        actionBtnEl.style.display = '';
        actionBtnEl.className = 'btn btn-secondary sync-action-btn';
        actionBtnEl.textContent = '⏸️';
        actionBtnEl.title = '暂停下载';
        actionBtnEl.dataset.syncAction = 'pause';
        actionBtnEl.dataset.softwareId = softwareId;
      } else if (task.stage === 'paused') {
        textTitleEl.innerHTML = `<span class="text-warning">⏸️ ${percent}%</span>`;
        textTitleEl.title = `已暂停 ${percent}%`;
        textSizeEl.innerText = `${dlStr}/${totalStr}`;
        fillEl.style.width = `${percent}%`;
        fillEl.style.background = 'linear-gradient(90deg, rgba(245, 158, 11, 0.3), rgba(245, 158, 11, 0.6))';
        fillEl.className = 'sync-inline-progress-fill';
        actionBtnEl.style.display = '';
        actionBtnEl.className = 'btn btn-primary sync-action-btn';
        actionBtnEl.textContent = '▶️';
        actionBtnEl.title = '继续断点续传';
        actionBtnEl.dataset.syncAction = 'resume';
        actionBtnEl.dataset.softwareId = softwareId;
      } else if (task.stage === 'verifying') {
        textTitleEl.innerHTML = `<span class="text-warning">🔒 校验哈希...</span>`;
        textTitleEl.title = '校验 SHA256 哈希...';
        textSizeEl.innerText = '99%';
        fillEl.style.width = '100%';
        fillEl.style.background = 'linear-gradient(90deg, rgba(59, 130, 246, 0.3), rgba(99, 102, 241, 0.6))';
        fillEl.className = 'sync-inline-progress-fill verifying';
        actionBtnEl.style.display = 'none';
      }
      return;
    }
  }

  container.dataset.domType = 'progress';
  const safeId = escapeHtml(softwareId);
  const isPaused = task.stage === 'paused';
  const isQueued = task.stage === 'queued';
  const isPrepare = task.stage === 'prepare' || task.stage === 'connecting' || isQueued;
  const isVerifying = task.stage === 'verifying';

  let titleHtml = `📥 ${percent}%`;
  let titleColor = 'color: var(--color-primary);';
  let fillStyle = `width: ${percent}%; background: linear-gradient(90deg, rgba(16, 185, 129, 0.3), rgba(16, 185, 129, 0.6));`;
  let btnHtml = `<button type="button" class="btn btn-secondary sync-action-btn" style="padding: 0.12rem 0.45rem; font-size: 0.72rem; line-height: 1; height: 22px;" data-sync-action="pause" data-software-id="${safeId}" title="暂停下载">⏸️</button>`;

  if (isPaused) {
    titleHtml = `⏸️ ${percent}%`;
    titleColor = 'color: var(--color-warning);';
    fillStyle = `width: ${percent}%; background: linear-gradient(90deg, rgba(245, 158, 11, 0.3), rgba(245, 158, 11, 0.6));`;
    btnHtml = `<button type="button" class="btn btn-primary sync-action-btn" style="padding: 0.12rem 0.45rem; font-size: 0.72rem; line-height: 1; height: 22px;" data-sync-action="resume" data-software-id="${safeId}" title="继续断点续传">▶️</button>`;
  } else if (isPrepare) {
    titleHtml = task.customTip || (isQueued ? '⏳ 排队等待槽位...' : '📡 正在连接 CDN...');
    fillStyle = `width: 25%; background: linear-gradient(90deg, rgba(59, 130, 246, 0.3), rgba(59, 130, 246, 0.6));`;
    btnHtml = `<button type="button" class="btn btn-secondary sync-action-btn" style="display:none; padding: 0.12rem 0.45rem; font-size: 0.72rem; line-height: 1; height: 22px;"></button>`;
  } else if (isVerifying) {
    titleHtml = '🔒 校验哈希...';
    titleColor = 'color: var(--color-warning);';
    fillStyle = `width: 100%; background: linear-gradient(90deg, rgba(59, 130, 246, 0.3), rgba(99, 102, 241, 0.6));`;
    btnHtml = `<button type="button" class="btn btn-secondary sync-action-btn" style="display:none; padding: 0.12rem 0.45rem; font-size: 0.72rem; line-height: 1; height: 22px;"></button>`;
  }

  container.innerHTML = `
    <div class="sync-action-cell-box">
      <div class="sync-inline-progress-pill">
        <div class="sync-inline-progress-fill ${isVerifying ? 'verifying' : ''}" style="${fillStyle}"></div>
        <div class="sync-inline-content">
          <div class="sync-inline-meta">
            <span class="sync-text-title text-xs font-mono" style="${titleColor}" title="${escapeHtml(titleHtml)}">${escapeHtml(titleHtml)}</span>
            <span class="sync-text-size text-[11px] text-muted font-mono flex-shrink-0">${isQueued ? '排队中' : (isPrepare ? '连接中' : (isVerifying ? '99%' : `${escapeHtml(dlStr)}/${escapeHtml(totalStr)}`))}</span>
          </div>
          <div class="flex items-center gap-1 flex-shrink-0" style="pointer-events: auto;">
            ${btnHtml}
            <button type="button" class="btn btn-secondary" style="padding: 0.12rem 0.45rem; font-size: 0.72rem; line-height: 1; height: 22px;" data-sync-action="cancel" data-software-id="${safeId}" title="取消并清理临时分片">⏹️</button>
          </div>
        </div>
      </div>
    </div>
  `;
}

async function pauseSyncTask(softwareId) {
  const p = syncProgressMap.get(softwareId) || { software_id: softwareId, percent: 0 };
  p.stage = 'paused';
  if (Array.isArray(p.sub_tasks)) {
    p.sub_tasks.forEach(s => { if (s && s.stage !== 'success' && s.stage !== 'failed') s.stage = 'paused'; });
  }
  syncProgressMap.set(softwareId, p);
  optimisticLocks.set(softwareId, { stage: 'paused', expiresAt: Date.now() + 1200 });
  renderRowActionOrProgress(softwareId, p);

  try {
    await fetchAPI('/api/v1/admin/sync/pause', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ software_id: softwareId })
    });
  } catch (err) {
    showToast('暂停失败: ' + err.message, 'error');
    optimisticLocks.delete(softwareId);
    startProgressPolling(true);
  }
}

async function resumeSyncTask(softwareId) {
  const p = syncProgressMap.get(softwareId) || { software_id: softwareId, percent: 0 };
  p.stage = 'prepare';
  p.customTip = '⏳ 正在恢复断点续传...';
  if (Array.isArray(p.sub_tasks)) {
    p.sub_tasks.forEach(s => { if (s && s.stage === 'paused') s.stage = 'connecting'; });
  }
  syncProgressMap.set(softwareId, p);
  optimisticLocks.set(softwareId, { stage: 'prepare', expiresAt: Date.now() + 1500 });
  renderRowActionOrProgress(softwareId, p);

  startProgressPolling(true);

  try {
    await fetchAPI('/api/v1/admin/sync/resume', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ software_id: softwareId })
    });
  } catch (err) {
    showToast('恢复失败: ' + err.message, 'error');
    optimisticLocks.delete(softwareId);
    p.stage = 'paused';
    renderRowActionOrProgress(softwareId, p);
  }
}

async function cancelSyncTask(softwareId) {
  syncProgressMap.delete(softwareId);
  optimisticLocks.set(softwareId, { stage: null, expiresAt: Date.now() + 1500 });
  renderRowActionOrProgress(softwareId, null);

  try {
    await fetchAPI('/api/v1/admin/sync/cancel', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ software_id: softwareId })
    });
  } catch (err) {
    showToast('取消失败: ' + err.message, 'error');
    optimisticLocks.delete(softwareId);
  }
}

function openSyncErrorModal(softwareId) {
  const task = syncProgressMap.get(softwareId);
  if (!task) return;
  currentViewingErrorTask = task;

  const swName = task.software_name || softwareId;
  document.getElementById('syncErrorSoftwareInfo').innerText = `${swName} (${softwareId}) - ${task.version || '最新版'}`;
  const urlEl = document.getElementById('syncErrorURL');
  if (task.download_url && (task.download_url.startsWith('http://') || task.download_url.startsWith('https://'))) {
    urlEl.innerHTML = `<div class="flex items-center justify-between gap-2">
      <span class="break-all select-all font-mono">${escapeHtml(task.download_url)}</span>
      <a href="${escapeHtml(task.download_url)}" target="_blank" rel="noopener noreferrer" class="btn btn-secondary btn-sm flex-shrink-0" style="font-size: 0.75rem; padding: 0.25rem 0.55rem; text-decoration: none; border-radius: 0.45rem;" title="在浏览器新标签页中打开直接下载">🌐 浏览器直下</a>
    </div>`;
  } else {
    urlEl.innerText = task.download_url || '未获取到直链';
  }
  document.getElementById('syncErrorDetail').innerText = task.error_msg || '未知异常错误';

  const hintEl = document.getElementById('syncErrorHint');
  if (hintEl) {
    const errLower = (task.error_msg || '').toLowerCase();
    const isTimeoutOrNet = /超时|timeout|deadline exceeded|无响应|connection reset|stream copy interrupted|broken pipe/.test(errLower);
    const isNotFound = /http 404|http 403|http 410|未检索到此软件/.test(errLower);
    if (errLower.includes('sha256') || errLower.includes('checksum mismatch')) {
      hintEl.innerHTML = '💡 <b>排查提示</b>：下载文件哈希与官方清单不一致，通常是因为上游厂商静默替换了安装包或官方源已停止维护该版本，SoftWeb 出于安全已自动拦截。请勿盲目重试；若确认可信且急需使用，可点击上方「浏览器直下」人工核验后，通过「版本包上传与管理」手工上传入库。';
    } else if (isTimeoutOrNet) {
      hintEl.innerHTML = '💡 <b>排查提示</b>：连接源站超时或传输中断（常见于切网、海外线路抖动或代理不通）。已下载的分片已保留，可直接点击「立即重试同步」续传；若持续超时，请在「系统配置中心 → 同步与调度」检查 HTTP/SOCKS5 代理设置。';
    } else if (isNotFound) {
      hintEl.innerHTML = '💡 <b>排查提示</b>：官方下载链接返回访问拒绝或资源不存在，该版本可能已被上游撤回或变更链接。建议先在「系统配置中心 → 官方数据源」重新抓取官方大盘元数据后再重试，或点击浏览器直下核实。';
    } else {
      hintEl.innerHTML = '💡 <b>排查提示</b>：如果是国外 GitHub/CDN 网络抖动，可稍后点击重试；若为特定企业防火墙/内网隔离，可在「系统配置中心 → 同步与调度」中配置 HTTP/SOCKS5 代理。';
    }
  }

  const retryBtn = document.getElementById('syncErrorRetryBtn');
  if (retryBtn) {
    retryBtn.onclick = () => {
      closeModal('syncErrorModal');
      triggerManualSync(softwareId);
    };
  }

  document.getElementById('syncErrorModal').style.display = 'flex';
}

function copySyncError() {
  if (!currentViewingErrorTask) return;
  const text = `【SoftWeb 软件同步失败详情】\n软件名称: ${currentViewingErrorTask.software_name || currentViewingErrorTask.software_id}\n软件ID: ${currentViewingErrorTask.software_id}\n版本: ${currentViewingErrorTask.version}\n下载直链: ${currentViewingErrorTask.download_url}\n失败原因: ${currentViewingErrorTask.error_msg}`;
  copyToClipboard(text).then(() => {
    showToast('失败日志已复制到剪贴板', 'success');
  }).catch(() => {
    showToast('复制失败，请手动选取文字复制', 'warning');
  });
}

function refreshSyncDashboardHeaderAndBadges() {
  const allTasks = Array.from(syncProgressMap.values()).filter(t => t && t.stage !== 'canceled');
  const ongoingTasks = allTasks.filter(t => t.stage === 'downloading' || t.stage === 'prepare' || t.stage === 'verifying' || t.stage === 'connecting' || t.stage === 'queued');
  const pausedTasks = allTasks.filter(t => t.stage === 'paused');
  const activeRunningTasks = [...ongoingTasks, ...pausedTasks];
  const failedTasks = allTasks.filter(t => t.stage === 'failed');

  const ongoingSlot = document.getElementById('syncOngoingSlot');
  const ongoingCountEl = document.getElementById('syncOngoingCount');
  const ongoingDot = document.getElementById('syncOngoingDot');

  const failedSlot = document.getElementById('syncFailedSlot');
  const failedCountEl = document.getElementById('syncFailedCount');
  const failedDot = document.getElementById('syncFailedDot');

  const viewIndicatorOngoing = document.getElementById('syncActiveViewIndicatorOngoing');
  const viewIndicatorFailed = document.getElementById('syncActiveViewIndicatorFailed');

  if (viewIndicatorOngoing) viewIndicatorOngoing.style.display = (syncFilterMode === 'active') ? 'inline' : 'none';
  if (viewIndicatorFailed) viewIndicatorFailed.style.display = (syncFilterMode === 'failed') ? 'inline' : 'none';

  if (ongoingCountEl) {
    ongoingCountEl.innerHTML = `${activeRunningTasks.length} <span class="text-xs font-normal text-muted">款</span>`;
  }
  if (ongoingSlot && ongoingDot) {
    if (activeRunningTasks.length > 0) {
      ongoingDot.style.background = '#3b82f6';
      ongoingDot.style.animation = 'pulse-soft 1.5s infinite';
    } else {
      ongoingDot.style.background = '#10b981';
      ongoingDot.style.animation = 'none';
    }
    ongoingDot.style.display = (syncFilterMode === 'active') ? 'none' : 'inline-block';

    if (syncFilterMode === 'active') {
      ongoingSlot.style.borderColor = 'var(--apple-blue)';
      ongoingSlot.style.background = 'rgba(0, 122, 255, 0.1)';
      ongoingSlot.style.boxShadow = '0 0 0 2px rgba(0, 122, 255, 0.18)';
    } else {
      ongoingSlot.style.borderColor = 'transparent';
      ongoingSlot.style.background = 'transparent';
      ongoingSlot.style.boxShadow = 'none';
    }
  }

  if (failedCountEl) {
    failedCountEl.innerHTML = `${failedTasks.length} <span class="text-xs font-normal text-muted">款</span>`;
    failedCountEl.style.color = failedTasks.length > 0 ? '#ef4444' : 'var(--text-color)';
  }
  if (failedSlot && failedDot) {
    if (failedTasks.length > 0) {
      failedDot.style.background = '#ef4444';
      failedDot.style.animation = 'pulse-soft 2s infinite';
    } else {
      failedDot.style.background = '#9ca3af';
      failedDot.style.animation = 'none';
    }
    failedDot.style.display = (syncFilterMode === 'failed') ? 'none' : 'inline-block';

    if (syncFilterMode === 'failed') {
      failedSlot.style.borderColor = '#ef4444';
      failedSlot.style.background = 'rgba(239, 68, 68, 0.1)';
      failedSlot.style.boxShadow = '0 0 0 2px rgba(239, 68, 68, 0.18)';
    } else {
      failedSlot.style.borderColor = failedTasks.length > 0 ? 'rgba(239, 68, 68, 0.35)' : 'transparent';
      failedSlot.style.background = failedTasks.length > 0 ? 'rgba(239, 68, 68, 0.04)' : 'transparent';
      failedSlot.style.boxShadow = 'none';
    }
  }

  const defaultActiveGroup = document.getElementById('defaultActiveTasksButtons');
  const defaultFailedGroup = document.getElementById('defaultFailedTasksButtons');
  if (defaultActiveGroup) defaultActiveGroup.style.display = syncFilterMode === 'active' ? 'flex' : 'none';
  if (defaultFailedGroup) defaultFailedGroup.style.display = syncFilterMode === 'failed' ? 'flex' : 'none';

  const batchActiveGroup = document.getElementById('batchActiveTasksButtons');
  const batchFailedGroup = document.getElementById('batchFailedTasksButtons');
  const batchCatalogGroup = document.getElementById('batchCatalogButtons');
  if (batchActiveGroup) batchActiveGroup.style.display = syncFilterMode === 'active' ? 'flex' : 'none';
  if (batchFailedGroup) batchFailedGroup.style.display = syncFilterMode === 'failed' ? 'flex' : 'none';
  if (batchCatalogGroup) batchCatalogGroup.style.display = syncFilterMode === 'all' ? 'flex' : 'none';

  const floatWidget = document.getElementById('globalSyncFloatingWidget');
  const pillTitle = document.getElementById('syncPillTitle');
  const pillSpeed = document.getElementById('syncPillSpeed');
  const pillDot = document.getElementById('syncPillDot');

  if (floatWidget && pillTitle) {
    if (syncFilterMode !== 'all') {
      floatWidget.classList.add('active');
      pillTitle.innerText = '✖ 返回大盘';
      if (pillDot) {
        pillDot.style.background = '#10b981';
        pillDot.style.animation = 'none';
      }
      if (pillSpeed) {
        if (ongoingTasks.length > 0) {
          const speedItems = ongoingTasks.filter(t => t.speed_str).map(t => t.speed_str);
          pillSpeed.style.display = speedItems.length > 0 ? 'inline' : 'none';
          pillSpeed.innerText = speedItems.length > 0 ? `⚡ ${speedItems[0]}` : '';
        } else {
          pillSpeed.style.display = 'none';
        }
      }
    } else if (ongoingTasks.length > 0) {
      floatWidget.classList.add('active');
      pillTitle.innerText = `🚀 正在同步 (${ongoingTasks.length})`;
      if (pillDot) {
        pillDot.style.background = '#10b981';
        pillDot.style.animation = 'pulse-soft 1.5s infinite';
      }
      const speedItems = ongoingTasks.filter(t => t.speed_str).map(t => t.speed_str);
      if (speedItems.length > 0 && pillSpeed) {
        pillSpeed.style.display = 'inline';
        pillSpeed.innerText = `⚡ ${speedItems[0]}`;
      } else if (pillSpeed) {
        pillSpeed.style.display = 'none';
      }
    } else if (pausedTasks.length > 0) {
      floatWidget.classList.remove('active');
      pillTitle.innerText = `⏸️ 已暂停 (${pausedTasks.length})`;
      if (pillDot) {
        pillDot.style.background = '#f59e0b';
        pillDot.style.animation = 'none';
      }
      if (pillSpeed) pillSpeed.style.display = 'none';
    } else if (failedTasks.length > 0) {
      floatWidget.classList.add('active');
      pillTitle.innerText = `⚠️ 失败待办 (${failedTasks.length})`;
      if (pillDot) {
        pillDot.style.background = '#ef4444';
        pillDot.style.animation = 'pulse-soft 2s infinite';
      }
      if (pillSpeed) pillSpeed.style.display = 'none';
    } else {
      floatWidget.classList.remove('active');
      pillTitle.innerText = '🚀 同步任务 (0)';
      if (pillDot) {
        pillDot.style.background = '#10b981';
        pillDot.style.animation = 'none';
      }
      if (pillSpeed) pillSpeed.style.display = 'none';
    }
  }
}

