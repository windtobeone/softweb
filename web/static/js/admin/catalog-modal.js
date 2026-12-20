// SoftWeb Admin Catalog Refresh Modal, Streaming Console & History Archive Module

let catalogSyncLogTimer = null;
let catalogModalLogTimer = null;
let isCatalogModalSyncTriggered = false;
let lastCatalogModalRunningState = false;
let lastModalLogSummary = '';
let lastInlineLogSummary = '';

let catalogHistoryPage = 1;
const catalogHistoryPageSize = 10;
let catalogHistoryTotal = 0;
let isViewingHistoricalCatalogLog = false;

function toggleCatalogSourceCard(srcVal) {
  const card = document.querySelector(`.catalog-src-card[data-source="${srcVal}"]`);
  if (!card) return;
  const input = card.querySelector('input[name="modalCatalogSources"]');
  if (!input) return;
  input.checked = !input.checked;
  updateCatalogModalSourceCardStyle();
}

function setCatalogModalSelectAll(selectAll) {
  document.querySelectorAll('input[name="modalCatalogSources"]').forEach(cb => {
    cb.checked = selectAll;
  });
  updateCatalogModalSourceCardStyle();
}

function toggleCatalogModalInvertSelection() {
  document.querySelectorAll('input[name="modalCatalogSources"]').forEach(cb => {
    cb.checked = !cb.checked;
  });
  updateCatalogModalSourceCardStyle();
}

function updateCatalogModalSourceCardStyle() {
  const cards = document.querySelectorAll('.catalog-src-card');
  let selectedCount = 0;

  cards.forEach(c => {
    const input = c.querySelector('input[name="modalCatalogSources"]');
    const srcVal = c.dataset.source || (input ? input.value : '');
    const dot = c.querySelector('.src-breathing-dot');

    if (input && input.checked) {
      selectedCount++;
      c.classList.add('selected');
      if (dot) dot.className = `src-breathing-dot active-${srcVal}`;
    } else {
      c.classList.remove('selected');
      if (dot) dot.className = 'src-breathing-dot idle';
    }
  });

  const startBtn = document.getElementById('catalogModalStartBtn');
  if (startBtn) {
    if (selectedCount === 0) {
      startBtn.disabled = true;
      startBtn.innerHTML = '<span>⚠️</span> 请先选择数据源';
    } else {
      startBtn.disabled = false;
      startBtn.innerHTML = '<span>🚀</span> 开始抓取';
    }
  }
}

async function openCatalogRefreshModal(defaultSource) {
  await refreshSourceFiltersUI();
  if (!defaultSource) {
    const currentFilter = document.getElementById('syncSourceFilter')?.value;
    if (currentFilter === '360_soft') defaultSource = '360';
    else if (currentFilter === 'qq_soft') defaultSource = 'qq';
    else if (currentFilter === 'winget') defaultSource = 'winget';
    else if (currentFilter === 'brew_cask') defaultSource = 'brew_cask';
    else defaultSource = '';
  }

  document.querySelectorAll('input[name="modalCatalogSources"]').forEach(cb => {
    cb.checked = Boolean(defaultSource && cb.value === defaultSource);
  });
  updateCatalogModalSourceCardStyle();

  const modal = document.getElementById('catalogRefreshModal');
  if (modal) modal.style.display = 'flex';

  isCatalogModalSyncTriggered = false;
  startCatalogModalPolling();
}

function closeCatalogRefreshModal() {
  const modal = document.getElementById('catalogRefreshModal');
  if (modal) modal.style.display = 'none';
  stopCatalogModalPolling();
  if (isCatalogModalSyncTriggered) {
    loadSyncCatalog(1, true);
    refreshSyncDashboardHeaderAndBadges();
  }
}

async function startCatalogRefreshFromModal() {
  const checkedBoxes = document.querySelectorAll('input[name="modalCatalogSources"]:checked');
  const selectedSources = Array.from(checkedBoxes).map(cb => cb.value);

  if (selectedSources.length === 0) {
    showToast('请至少勾选一个数据源！', 'warning');
    return;
  }

  const startBtn = document.getElementById('catalogModalStartBtn');
  const statusBadge = document.getElementById('catalogModalStatusBadge');
  const consoleEl = document.getElementById('catalogModalLogConsole');

  if (startBtn) {
    startBtn.disabled = true;
    startBtn.innerHTML = '<span>⏳</span> 正在启动...';
  }
  if (statusBadge) {
    statusBadge.innerHTML = '<span class="badge badge-warning">🔄 正在启动大盘采集...</span>';
  }
  if (consoleEl) {
    consoleEl.innerHTML = `<div style="color: #60a5fa;">🚀 正在向服务端下发元数据同步指令 (已选 ${selectedSources.length} 个源: ${escapeHtml(selectedSources.join(', '))})...</div>`;
  }

  isCatalogModalSyncTriggered = true;

  try {
    const res = await fetchAPI('/api/v1/admin/sync/catalog/refresh', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ sources: selectedSources })
    });
    showToast(res.msg || '大盘元数据采集任务已在后台启动！', 'success');
    startCatalogModalPolling();
  } catch (err) {
    showToast(err.message, 'error');
    updateCatalogModalSourceCardStyle();
    if (statusBadge) {
      statusBadge.innerHTML = '<span class="badge badge-danger">❌ 启动失败</span>';
    }
  }
}

async function copyConsoleElementLogs(elementId, placeholderPrefix) {
  const consoleEl = document.getElementById(elementId);
  if (!consoleEl) return;
  const text = consoleEl.innerText.trim();
  if (!text || text.startsWith(placeholderPrefix)) {
    showToast('暂无日志可复制', 'info');
    return;
  }
  try {
    await copyToClipboard(text);
    showToast('已复制全部日志到剪贴板', 'success');
  } catch (_) {
    showToast('复制失败，请手动选取文字复制', 'warning');
  }
}

function copyCatalogModalLogs() {
  return copyConsoleElementLogs('catalogModalLogConsole', '// 选择上方数据源');
}

function copyCatalogSyncInlineLogs() {
  return copyConsoleElementLogs('catalogSyncInlineLogConsole', '暂无正在运行');
}

function startCatalogModalPolling() {
  if (catalogModalLogTimer) clearInterval(catalogModalLogTimer);
  pollCatalogModalLogs();
  catalogModalLogTimer = setInterval(pollCatalogModalLogs, 800);
}

function stopCatalogModalPolling() {
  if (catalogModalLogTimer) {
    clearInterval(catalogModalLogTimer);
    catalogModalLogTimer = null;
  }
}

function formatLogTerminalLine(line) {
  let textColor = '#e2e8f0';
  if (line.includes('❌') || line.includes('Error') || line.includes('failed') || line.includes('异常')) {
    textColor = '#f87171';
  } else if (line.includes('✅') || line.includes('completed') || line.includes('成功') || line.includes('🎉')) {
    textColor = '#34d399';
  } else if (line.includes('🚀') || line.includes('Starting')) {
    textColor = '#60a5fa';
  } else if (line.includes('⏭️')) {
    textColor = '#94a3b8';
  }

  const match = line.match(/^(\[\d{4}-\d{2}-\d{2}\s\d{2}:\d{2}:\d{2}\])\s*(.*)$/);
  if (match) {
    return `<div style="color: ${textColor}; line-height: 1.6; margin-bottom: 2px; user-select: text !important;"><span style="color: #64748b; font-size: 0.72rem; margin-right: 6px; user-select: text !important;">${match[1]}</span>${escapeHtml(match[2])}</div>`;
  }
  return `<div style="color: ${textColor}; line-height: 1.6; margin-bottom: 2px; user-select: text !important;">${escapeHtml(line)}</div>`;
}

async function pollCatalogModalLogs() {
  try {
    const res = await fetchAPI('/api/v1/admin/sync/catalog/logs');
    if (!res.data) return;

    const isRunning = res.data.is_running;
    const currentSource = res.data.current_source || '-';
    const logs = res.data.logs || [];

    const startBtn = document.getElementById('catalogModalStartBtn');
    const statusBadge = document.getElementById('catalogModalStatusBadge');
    const countEl = document.getElementById('catalogModalLineCount');
    const consoleEl = document.getElementById('catalogModalLogConsole');

    if (countEl) countEl.innerText = `${logs.length} 行日志`;

    if (statusBadge) {
      if (isRunning) {
        statusBadge.innerHTML = `<span class="badge badge-warning">🔄 正在流式采集中... (${escapeHtml(currentSource)})</span>`;
      } else {
        statusBadge.innerHTML = lastCatalogModalRunningState && isCatalogModalSyncTriggered
          ? '<span class="badge badge-success">✅ 采集全部完成！</span>'
          : '<span class="badge badge-success">🟢 运行就绪 (Idle)</span>';
      }
    }

    if (startBtn) {
      if (isRunning) {
        startBtn.disabled = true;
        startBtn.innerHTML = '<span>⏳</span> 正在流式采集中...';
      } else {
        updateCatalogModalSourceCardStyle();
      }
    }

    const newLogSummary = `${logs.length}_${logs.length > 0 ? logs[logs.length - 1] : ''}`;
    if (consoleEl && logs.length > 0 && lastModalLogSummary !== newLogSummary) {
      const isNearBottom = (consoleEl.scrollHeight - consoleEl.scrollTop - consoleEl.clientHeight) <= 45;
      lastModalLogSummary = newLogSummary;
      consoleEl.innerHTML = logs.map(formatLogTerminalLine).join('');
      if (isNearBottom) consoleEl.scrollTop = consoleEl.scrollHeight;
    }

    if (lastCatalogModalRunningState && !isRunning && isCatalogModalSyncTriggered) {
      showToast('🎉 官方大盘元数据采集已顺利完成！', 'success');
      loadSyncCatalog(1, true);
      refreshSyncDashboardHeaderAndBadges();
      isCatalogModalSyncTriggered = false;
      updateCatalogModalSourceCardStyle();
      stopCatalogModalPolling();
    }

    if (!isRunning && !isCatalogModalSyncTriggered) {
      stopCatalogModalPolling();
    }

    lastCatalogModalRunningState = isRunning;
  } catch (err) {
    console.warn('Failed to poll catalog modal logs:', err);
    const statusBadge = document.getElementById('catalogModalStatusBadge');
    if (statusBadge && isCatalogModalSyncTriggered) {
      statusBadge.innerHTML = '<span class="badge badge-danger">⚠️ 与服务端连接中断 (服务可能已退出或正在重启)</span>';
    }
  }
}

function startCatalogLogPolling() {
  if (catalogSyncLogTimer) clearInterval(catalogSyncLogTimer);
  isViewingHistoricalCatalogLog = false;
  const resumeBtn = document.getElementById('catalogResumeLiveBtn');
  if (resumeBtn) resumeBtn.style.display = 'none';

  pollCatalogLogs(true);
  loadCatalogHistory(1);
  catalogSyncLogTimer = setInterval(pollCatalogLogs, 1000);
}

function stopCatalogLogPolling() {
  if (catalogSyncLogTimer) {
    clearInterval(catalogSyncLogTimer);
    catalogSyncLogTimer = null;
  }
}

function resumeCatalogLivePolling() {
  isViewingHistoricalCatalogLog = false;
  const resumeBtn = document.getElementById('catalogResumeLiveBtn');
  if (resumeBtn) resumeBtn.style.display = 'none';
  startCatalogLogPolling();
  showToast('已恢复实时流式监控模式', 'success');
}

async function pollCatalogLogs(force = false) {
  if (isViewingHistoricalCatalogLog && !force) return;

  try {
    const res = await fetchAPI('/api/v1/admin/sync/catalog/logs');
    if (!res.data) return;

    const isRunning = res.data.is_running;
    const currentSource = res.data.current_source || '-';
    const logs = res.data.logs || [];
    const consoleEl = document.getElementById('catalogSyncInlineLogConsole');
    const statusEl = document.getElementById('catalogLogStatStatus');
    const sourceEl = document.getElementById('catalogLogStatSource');
    const countEl = document.getElementById('catalogLogStatLineCount');

    if (statusEl) {
      statusEl.innerHTML = isRunning
        ? '<span class="badge badge-warning">🔄 正在流式采集中...</span>'
        : '<span class="badge badge-success">🟢 运行就绪 (Idle)</span>';
    }
    if (sourceEl) {
      sourceEl.innerText = getSourceDisplayName(currentSource);
      sourceEl.title = `目标数据源: ${currentSource}`;
    }
    if (countEl) {
      countEl.innerText = `${logs.length} 行`;
    }

    const newLogSummary = `${logs.length}_${logs.length > 0 ? logs[logs.length - 1] : ''}`;
    if (consoleEl && logs.length > 0 && (lastInlineLogSummary !== newLogSummary || force)) {
      const isNearBottom = (consoleEl.scrollHeight - consoleEl.scrollTop - consoleEl.clientHeight) <= 45;
      lastInlineLogSummary = newLogSummary;
      consoleEl.innerHTML = logs.map(formatLogTerminalLine).join('');
      if (isNearBottom || force) consoleEl.scrollTop = consoleEl.scrollHeight;
    }
  } catch (err) {
    console.warn('Failed to poll catalog logs:', err);
  }
}

async function clearCatalogSyncLocalLogs() {
  try {
    await fetchAPI('/api/v1/admin/sync/catalog/clear', { method: 'POST' });
    const consoleEl = document.getElementById('catalogSyncInlineLogConsole');
    if (consoleEl) consoleEl.innerHTML = '<div class="text-muted">控制台输出已清空</div>';
    const countEl = document.getElementById('catalogLogStatLineCount');
    if (countEl) countEl.innerText = '0 行';
    showToast('控制台日志已成功清空', 'success');
  } catch (err) {
    showToast('清空失败: ' + err.message, 'error');
  }
}

async function loadCatalogHistory(page = 1) {
  catalogHistoryPage = page;
  const tbody = document.getElementById('catalogHistoryTableBody');
  if (!tbody) return;

  try {
    const res = await fetchAPI(`/api/v1/admin/sync/catalog/history?page=${page}&page_size=${catalogHistoryPageSize}`);
    const items = res.data?.items || [];
    catalogHistoryTotal = res.data?.total || 0;

    if (items.length === 0) {
      tbody.innerHTML = '<tr><td colspan="6" class="text-center text-muted py-6">暂无历史大盘采集归档记录</td></tr>';
    } else {
      tbody.innerHTML = items.map(item => {
        const rawSrc = String(item.source || '');
        const meta = SOURCE_META[rawSrc.toLowerCase()];
        const sourceBadge = meta
          ? (meta.colorStyle
              ? `<span class="badge" style="${meta.colorStyle}">${escapeHtml(meta.full)}</span>`
              : `<span class="badge ${meta.badgeClass}">${escapeHtml(meta.full)}</span>`)
          : `<span class="badge badge-primary font-mono">${escapeHtml(rawSrc.toUpperCase())}</span>`;

        let statusBadge = '<span class="badge badge-danger">❌ 采集异常</span>';
        if (item.status === 'success') statusBadge = '<span class="badge badge-success">✅ 采集入库成功</span>';
        else if (item.status === 'partial') statusBadge = '<span class="badge badge-warning">⚠️ 部分源异常</span>';

        const durationSec = ((item.duration_ms || 0) / 1000).toFixed(1) + ' 秒';
        const countStr = (item.collected_count || 0).toLocaleString() + ' 款';

        return `
          <tr>
            <td class="font-mono text-xs">${escapeHtml(item.created_at || '-')}</td>
            <td>${sourceBadge}</td>
            <td style="text-align: center;">${statusBadge}</td>
            <td style="text-align: center;" class="font-bold text-success">${escapeHtml(countStr)}</td>
            <td style="text-align: center;" class="font-mono text-xs">${escapeHtml(durationSec)}</td>
            <td style="text-align: center;">
              <button type="button" class="btn btn-secondary btn-sm" data-action="view-catalog-history" data-id="${Number(item.id)}">🔍 查看完整流水</button>
            </td>
          </tr>
        `;
      }).join('');
    }

    const totalPages = Math.ceil(catalogHistoryTotal / catalogHistoryPageSize) || 1;
    const pageNumEl = document.getElementById('catalogHistoryPageNum');
    if (pageNumEl) pageNumEl.innerText = `${catalogHistoryPage} / ${totalPages}`;

    const infoEl = document.getElementById('catalogHistoryPaginationInfo');
    if (infoEl) {
      const start = catalogHistoryTotal === 0 ? 0 : (catalogHistoryPage - 1) * catalogHistoryPageSize + 1;
      const end = Math.min(catalogHistoryPage * catalogHistoryPageSize, catalogHistoryTotal);
      infoEl.innerText = `显示第 ${start} 至 ${end} 条，共 ${catalogHistoryTotal} 轮历史大盘采集`;
    }

    const prevBtn = document.getElementById('catalogHistoryPrevBtn');
    const nextBtn = document.getElementById('catalogHistoryNextBtn');
    if (prevBtn) prevBtn.disabled = catalogHistoryPage <= 1;
    if (nextBtn) nextBtn.disabled = catalogHistoryPage >= totalPages;
  } catch (err) {
    tbody.innerHTML = `<tr><td colspan="6" class="text-center text-danger py-6">加载历史失败: ${escapeHtml(err.message)}</td></tr>`;
  }
}

function changeCatalogHistoryPage(delta) {
  const totalPages = Math.ceil(catalogHistoryTotal / catalogHistoryPageSize) || 1;
  const targetPage = catalogHistoryPage + delta;
  if (targetPage >= 1 && targetPage <= totalPages) {
    loadCatalogHistory(targetPage);
  }
}

async function viewCatalogHistoryDetail(id) {
  const reqSeq = ++catalogHistoryDetailReqSeq;
  try {
    const res = await fetchAPI(`/api/v1/admin/sync/catalog/history/detail?id=${encodeURIComponent(id)}`);
    if (reqSeq !== catalogHistoryDetailReqSeq) return;
    const data = res.data;
    if (!data) return;

    isViewingHistoricalCatalogLog = true;
    stopCatalogLogPolling();

    const resumeBtn = document.getElementById('catalogResumeLiveBtn');
    if (resumeBtn) resumeBtn.style.display = 'inline-block';

    const consoleEl = document.getElementById('catalogSyncInlineLogConsole');
    const sourceEl = document.getElementById('catalogLogStatSource');
    const countEl = document.getElementById('catalogLogStatLineCount');
    const statusEl = document.getElementById('catalogLogStatStatus');

    const srcName = getSourceDisplayName(data.source);

    if (sourceEl) {
      sourceEl.innerText = `${srcName} (历史)`;
      sourceEl.title = `历史批次: ${data.batch_id} (${data.created_at})`;
    }
    if (statusEl) statusEl.innerHTML = '<span class="badge" style="background:#64748b;color:#fff;">📜 历史归档模式</span>';

    const lines = (data.detail_logs || '').split('\n').filter(l => l.trim() !== '');
    if (countEl) countEl.innerText = `${lines.length} 行`;

    if (consoleEl) {
      consoleEl.innerHTML = lines.map(formatLogTerminalLine).join('');
      consoleEl.scrollTop = 0;
    }

    showToast(`已成功载入批次 [${data.batch_id}] 的历史完整流水`, 'success');
  } catch (err) {
    if (reqSeq !== catalogHistoryDetailReqSeq) return;
    showToast('获取历史详情失败: ' + err.message, 'error');
  }
}

