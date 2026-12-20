// SoftWeb Admin Audit Logs & Notification Connectivity Test Module

let currentLogSubTab = 'download';
let downloadLogPage = 1;
const downloadLogPageSize = 20;
let downloadLogTotal = 0;
let downloadLogDebounceTimer = null;

let syncLogPage = 1;
const syncLogPageSize = 20;
let syncLogTotal = 0;
let syncLogDebounceTimer = null;

function loadLogsTab() {
  switchLogSubTab(currentLogSubTab);
}

function switchLogSubTab(subTab) {
  currentLogSubTab = subTab;
  document.querySelectorAll('.log-subtab-btn').forEach(btn => {
    btn.classList.remove('btn-primary');
    btn.classList.add('btn-secondary');
  });

  const activeBtn = document.getElementById(`subtab-btn-${subTab}`);
  if (activeBtn) {
    activeBtn.classList.remove('btn-secondary');
    activeBtn.classList.add('btn-primary');
  }

  document.getElementById('log-subtab-download').style.display = (subTab === 'download') ? 'block' : 'none';
  document.getElementById('log-subtab-sync').style.display = (subTab === 'sync') ? 'block' : 'none';
  document.getElementById('log-subtab-notify').style.display = (subTab === 'notify') ? 'block' : 'none';
  const catalogSubPanel = document.getElementById('log-subtab-catalog');
  if (catalogSubPanel) catalogSubPanel.style.display = (subTab === 'catalog') ? 'block' : 'none';

  if (subTab === 'download') {
    stopCatalogLogPolling();
    loadDownloadLogs(downloadLogPage);
  } else if (subTab === 'sync') {
    stopCatalogLogPolling();
    loadSyncLogs(syncLogPage);
  } else if (subTab === 'catalog') {
    startCatalogLogPolling();
  } else if (subTab === 'notify') {
    stopCatalogLogPolling();
    loadNotifyChannelsStatus();
  } else {
    stopCatalogLogPolling();
  }
}

// --- 1. 用户下载审计日志 ---
function debounceLoadDownloadLogs() {
  clearTimeout(downloadLogDebounceTimer);
  downloadLogDebounceTimer = setTimeout(() => {
    loadDownloadLogs(1);
  }, 300);
}

async function loadDownloadLogs(page = 1) {
  const reqSeq = ++downloadLogsReqSeq;
  downloadLogPage = page;
  const keyword = (document.getElementById('downloadLogKeyword')?.value || '').trim();
  const tbody = document.getElementById('downloadLogTableBody');
  if (!tbody) return;

  if (tbody.children.length === 0) {
    tbody.innerHTML = '<tr><td colspan="5" class="text-center py-6 text-muted">⏳ 正在加载下载审计数据...</td></tr>';
  } else {
    tbody.style.opacity = '0.5';
    tbody.style.pointerEvents = 'none';
  }

  try {
    const url = `/api/v1/admin/logs/download?keyword=${encodeURIComponent(keyword)}&page=${page}&page_size=${downloadLogPageSize}`;
    const res = await fetchAPI(url);
    if (reqSeq !== downloadLogsReqSeq) return;
    const data = res.data || {};
    const list = data.list || [];
    downloadLogTotal = data.total || 0;

    if (data.stats) {
      document.getElementById('logStatTodayDownloads').innerText = `${data.stats.today_downloads || 0} 次`;
      document.getElementById('logStatTotalDownloads').innerText = `${data.stats.total_downloads || 0} 条`;
      document.getElementById('logStatUniqueIPs').innerText = `${data.stats.unique_ips_count || 0} 个`;
      document.getElementById('logStatTopSoftware').innerText = data.stats.top_software || '暂无';
    }

    if (list.length === 0) {
      tbody.innerHTML = '<tr><td colspan="5" class="text-center py-8 text-muted">暂无符合条件的下载记录</td></tr>';
      updateDownloadLogPagination();
      return;
    }

    tbody.innerHTML = list.map(item => {
      const rawUA = item.user_agent || '';
      const shortUA = rawUA.length > 55 ? rawUA.substring(0, 55) + '...' : rawUA;
      const uaDisplay = rawUA ? `<span class="text-xs text-muted" title="${escapeHtml(rawUA)}">${escapeHtml(shortUA)}</span>` : '<span class="text-xs text-muted">未知</span>';
      const safeIP = escapeHtml(item.client_ip || '-');
      return `
        <tr>
          <td><span class="text-xs font-mono">${escapeHtml(item.downloaded_at)}</span></td>
          <td><strong>${escapeHtml(item.software_name)}</strong></td>
          <td style="text-align: center;">
            <span class="badge badge-primary">${escapeHtml(item.version)}</span>
            <span class="badge badge-gray text-xs">${escapeHtml(item.os)}/${escapeHtml(item.arch)}</span>
          </td>
          <td>
            <span class="badge badge-gray font-mono cursor-pointer" data-copy-ip="${safeIP}" title="点击复制 IP">
              📍 ${safeIP}
            </span>
          </td>
          <td>${uaDisplay}</td>
        </tr>
      `;
    }).join('');

    updateDownloadLogPagination();
  } catch (err) {
    if (reqSeq !== downloadLogsReqSeq) return;
    tbody.innerHTML = `<tr><td colspan="5" class="text-center py-6 text-danger">加载失败: ${escapeHtml(err.message)}</td></tr>`;
  } finally {
    if (reqSeq === downloadLogsReqSeq) {
      tbody.style.opacity = '1';
      tbody.style.pointerEvents = 'auto';
    }
  }
}

function updateDownloadLogPagination() {
  const start = downloadLogTotal === 0 ? 0 : (downloadLogPage - 1) * downloadLogPageSize + 1;
  const end = Math.min(downloadLogTotal, downloadLogPage * downloadLogPageSize);
  const totalPages = Math.max(1, Math.ceil(downloadLogTotal / downloadLogPageSize));

  const info = document.getElementById('downloadLogPaginationInfo');
  if (info) info.innerText = `显示第 ${start} 至 ${end} 条，共 ${downloadLogTotal} 条记录 (第 ${downloadLogPage}/${totalPages} 页)`;

  const prevBtn = document.getElementById('downloadLogPrevBtn');
  const nextBtn = document.getElementById('downloadLogNextBtn');
  const numSpan = document.getElementById('downloadLogPageNum');

  if (prevBtn) prevBtn.disabled = (downloadLogPage <= 1);
  if (nextBtn) nextBtn.disabled = (downloadLogPage >= totalPages);
  if (numSpan) numSpan.innerText = downloadLogPage;
}

function changeDownloadLogPage(delta) {
  const maxPage = Math.max(1, Math.ceil(downloadLogTotal / downloadLogPageSize));
  const newPage = downloadLogPage + delta;
  if (newPage >= 1 && newPage <= maxPage) {
    loadDownloadLogs(newPage);
  }
}

async function clearDownloadLogsModal() {
  const ok = await showConfirm({
    title: '清理下载审计日志',
    message: '确定要清理历史下载审计日志吗？',
    tip: '⚠️ 此操作不可逆！点击【确认清理】将永久清除所有历史下载审计流水记录。',
    confirmText: '确认清理',
    cancelText: '取消',
    type: 'danger'
  });
  if (!ok) return;
  try {
    await fetchAPI('/api/v1/admin/logs/download/clear', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ keep_days: 0 })
    });
    showToast('历史下载日志清理成功！', 'success');
    loadDownloadLogs(1);
  } catch (err) {
    showToast(err.message, 'error');
  }
}

// --- 2. 同步与调度任务日志 ---
function debounceLoadSyncLogs() {
  clearTimeout(syncLogDebounceTimer);
  syncLogDebounceTimer = setTimeout(() => {
    loadSyncLogs(1);
  }, 300);
}

async function loadSyncLogs(page = 1) {
  const reqSeq = ++syncLogsReqSeq;
  syncLogPage = page;
  const keyword = (document.getElementById('syncLogKeyword')?.value || '').trim();
  const status = document.getElementById('syncLogStatusFilter')?.value || 'ALL';
  const tbody = document.getElementById('syncLogTableBody');
  if (!tbody) return;

  if (tbody.children.length === 0) {
    tbody.innerHTML = '<tr><td colspan="5" class="text-center py-6 text-muted">⏳ 正在加载同步任务日志...</td></tr>';
  } else {
    tbody.style.opacity = '0.5';
    tbody.style.pointerEvents = 'none';
  }

  try {
    const url = `/api/v1/admin/logs/sync?keyword=${encodeURIComponent(keyword)}&status=${encodeURIComponent(status)}&page=${page}&page_size=${syncLogPageSize}`;
    const res = await fetchAPI(url);
    if (reqSeq !== syncLogsReqSeq) return;
    const data = res.data || {};
    const list = data.list || [];
    syncLogTotal = data.total || 0;

    if (data.stats) {
      document.getElementById('syncLogStatTotal').innerText = `${data.stats.total_count || 0} 次`;
      document.getElementById('syncLogStatSuccess').innerText = `${data.stats.success_count || 0} 个`;
      document.getElementById('syncLogStatFailed').innerText = `${data.stats.failed_count || 0} 个`;
      document.getElementById('syncLogStatRate').innerText = `${(data.stats.success_rate || 0).toFixed(1)}%`;
    }

    if (list.length === 0) {
      tbody.innerHTML = '<tr><td colspan="5" class="text-center py-8 text-muted">暂无符合条件的同步执行记录</td></tr>';
      updateSyncLogPagination();
      return;
    }

    tbody.innerHTML = list.map(item => {
      const isSuccess = (item.status || '').toUpperCase() === 'SUCCESS';
      const isPending = (item.status || '').toUpperCase() === 'PENDING';

      let statusBadge = '<span class="badge badge-success">● 成功 (SUCCESS)</span>';
      if (isPending) {
        statusBadge = '<span class="badge badge-warning">⏳ 进行中 (PENDING)</span>';
      } else if (!isSuccess) {
        statusBadge = `<span class="badge badge-danger">✕ 失败 (${escapeHtml(item.status)})</span>`;
      }

      let resultHTML = '<span class="text-xs text-success">文件落盘与 SHA256 校验完毕</span>';
      if (!isSuccess && item.error_message) {
        const rawErr = String(item.error_message);
        const shortErr = rawErr.length > 60 ? rawErr.substring(0, 60) + '...' : rawErr;
        resultHTML = `
          <div class="flex items-center gap-2">
            <span class="text-xs text-danger font-mono">${escapeHtml(shortErr)}</span>
            <button type="button" class="btn btn-secondary btn-sm" style="padding: 0.1rem 0.35rem; font-size: 0.7rem;" data-action="show-sync-log-err" data-err="${escapeHtml(rawErr)}">查看明细</button>
          </div>
        `;
      }

      return `
        <tr>
          <td><span class="text-xs font-mono">${escapeHtml(item.synced_at)}</span></td>
          <td>
            <div class="font-bold text-sm leading-tight">${escapeHtml(item.software_name)}</div>
            <div class="text-xs text-muted font-mono">${escapeHtml(item.software_id)}</div>
          </td>
          <td style="text-align: center;">
            <span class="badge badge-primary">${escapeHtml(item.version)}</span>
            <span class="badge badge-gray text-xs">${escapeHtml(item.os)}/${escapeHtml(item.arch)}</span>
          </td>
          <td style="text-align: center;">${statusBadge}</td>
          <td>${resultHTML}</td>
        </tr>
      `;
    }).join('');

    updateSyncLogPagination();
  } catch (err) {
    if (reqSeq !== syncLogsReqSeq) return;
    tbody.innerHTML = `<tr><td colspan="5" class="text-center py-6 text-danger">加载失败: ${escapeHtml(err.message)}</td></tr>`;
  } finally {
    if (reqSeq === syncLogsReqSeq) {
      tbody.style.opacity = '1';
      tbody.style.pointerEvents = 'auto';
    }
  }
}

function updateSyncLogPagination() {
  const start = syncLogTotal === 0 ? 0 : (syncLogPage - 1) * syncLogPageSize + 1;
  const end = Math.min(syncLogTotal, syncLogPage * syncLogPageSize);
  const totalPages = Math.max(1, Math.ceil(syncLogTotal / syncLogPageSize));

  const info = document.getElementById('syncLogPaginationInfo');
  if (info) info.innerText = `显示第 ${start} 至 ${end} 条，共 ${syncLogTotal} 条记录 (第 ${syncLogPage}/${totalPages} 页)`;

  const prevBtn = document.getElementById('syncLogPrevBtn');
  const nextBtn = document.getElementById('syncLogNextBtn');
  const numSpan = document.getElementById('syncLogPageNum');

  if (prevBtn) prevBtn.disabled = (syncLogPage <= 1);
  if (nextBtn) nextBtn.disabled = (syncLogPage >= totalPages);
  if (numSpan) numSpan.innerText = syncLogPage;
}

function changeSyncLogPage(delta) {
  const maxPage = Math.max(1, Math.ceil(syncLogTotal / syncLogPageSize));
  const newPage = syncLogPage + delta;
  if (newPage >= 1 && newPage <= maxPage) {
    loadSyncLogs(newPage);
  }
}

async function clearSyncLogsModal() {
  const ok = await showConfirm({
    title: '清理同步调度日志',
    message: '确定要清理历史同步调度日志吗？',
    tip: '⚠️ 此操作不可逆！点击【确认清理】将永久清除所有历史同步日志流水记录。',
    confirmText: '确认清理',
    cancelText: '取消',
    type: 'danger'
  });
  if (!ok) return;
  try {
    await fetchAPI('/api/v1/admin/logs/sync/clear', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ keep_days: 0 })
    });
    showToast('历史同步调度日志清理成功！', 'success');
    loadSyncLogs(1);
  } catch (err) {
    showToast(err.message, 'error');
  }
}

// --- 3. 告警通知连通性测试 ---
async function loadNotifyChannelsStatus() {
  try {
    const res = await fetchAPI('/api/v1/admin/config');
    const c = res.data;
    const wecomEl = document.getElementById('notifyStatWeCom');
    const dingtalkEl = document.getElementById('notifyStatDingTalk');
    const feishuEl = document.getElementById('notifyStatFeiShu');
    const emailEl = document.getElementById('notifyStatEmail');

    if (wecomEl) {
      wecomEl.innerHTML = (c?.notify?.wecom_configured || c?.notify?.wecom_webhook)
        ? '<span class="badge badge-success">🟢 已配置 Webhook</span>'
        : '<span class="badge" style="background:rgba(255,255,255,0.08);color:#94a3b8;">⚪ 未配置</span>';
    }
    if (dingtalkEl) {
      dingtalkEl.innerHTML = (c?.notify?.dingtalk_configured || c?.notify?.dingtalk_webhook)
        ? '<span class="badge badge-success">🟢 已配置 Webhook</span>'
        : '<span class="badge" style="background:rgba(255,255,255,0.08);color:#94a3b8;">⚪ 未配置</span>';
    }
    if (feishuEl) {
      feishuEl.innerHTML = '<span class="badge" style="background:rgba(255,255,255,0.08);color:#94a3b8;">⚪ 暂不支持</span>';
    }
    if (emailEl) {
      emailEl.innerHTML = c?.notify?.email_enabled
        ? '<span class="badge badge-success">🟢 已启用 SMTP</span>'
        : '<span class="badge" style="background:rgba(255,255,255,0.08);color:#94a3b8;">⚪ 未配置 SMTP</span>';
    }
  } catch (err) {
    console.warn('Failed to load notify status:', err);
  }
}

async function triggerNotificationTest() {
  const channel = document.getElementById('notifyTestChannelSelect')?.value || '全部已启用通道';
  const consoleEl = document.getElementById('notifyTestResultConsole');
  const btn = document.getElementById('sendNotifyTestBtn');

  if (btn) {
    btn.disabled = true;
    btn.innerText = '⏳ 正在向 Webhook 广播测试消息...';
  }
  if (consoleEl) {
    consoleEl.innerHTML = `<div class="text-primary font-bold">🚀 [${escapeHtml(new Date().toLocaleTimeString())}] 正在向【${escapeHtml(channel)}】派发测试告警广播...</div>`;
  }

  try {
    const res = await fetchAPI('/api/v1/admin/notify/test', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ channel: channel })
    });
    showToast(res.msg || '测试告警广播已成功发出！请检查对应机器人群', 'success');
    if (consoleEl) {
      consoleEl.innerHTML += `<div class="text-success mt-1">✅ [${escapeHtml(new Date().toLocaleTimeString())}] 广播成功: ${escapeHtml(res.msg || '消息已成功推送至机器人网关')}</div>`;
      consoleEl.innerHTML += '<div class="text-muted text-xs mt-2">💡 请在对应企业微信/钉钉群中查收由「局域网软件源调度引擎」发出的 Markdown 测试卡片。</div>';
    }
  } catch (err) {
    showToast(err.message, 'error');
    if (consoleEl) {
      consoleEl.innerHTML += `<div class="text-danger mt-1">❌ [${escapeHtml(new Date().toLocaleTimeString())}] 广播异常: ${escapeHtml(err.message)}</div>`;
      consoleEl.innerHTML += '<div class="text-muted text-xs mt-2">💡 建议检查「系统配置中心」中的 Webhook 地址格式以及服务器出口外网网络连通性。</div>';
    }
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.innerText = '🚀 立即发送测试告警消息';
    }
  }
}

