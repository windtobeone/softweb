// SoftWeb Admin Console Core State, Auth, Navigation & Shared Helpers

let adminSoftwares = [];
let adminCategories = [];
let adminPackages = [];
let adminNotices = [];
let adminRetentionConfig = { keepVersionsDefault: 3, displayVersionsLimit: 3 };
let statsPollTimer = null;
let activeUploadXHR = null;
let packagesReqSeq = 0;
let syncCatalogReqSeq = 0;
let downloadLogsReqSeq = 0;
let syncLogsReqSeq = 0;
let catalogHistoryDetailReqSeq = 0;

const VALID_ADMIN_TABS = ['software', 'packages', 'health', 'categories', 'notices', 'sync', 'stats', 'logs', 'config'];
let currentActiveTab = 'software';

const VALID_CONFIG_SUBTABS = ['sync', 'sources', 'portal', 'notify'];
let currentConfigSubTab = (() => {
  try {
    const saved = localStorage.getItem('softweb_admin_config_subtab');
    return VALID_CONFIG_SUBTABS.includes(saved) ? saved : 'sync';
  } catch (e) {
    return 'sync';
  }
})();

const SOURCE_META = {
  qq_soft: { label: '腾讯源', full: '腾讯中心', badgeClass: 'badge-success', colorStyle: 'background:#22c55e;color:#fff;' },
  qq: { label: '腾讯源', full: '腾讯中心', badgeClass: 'badge-success', colorStyle: 'background:#22c55e;color:#fff;' },
  '360_soft': { label: '360源', full: '360 宝库', badgeClass: 'badge-primary', colorStyle: 'background:#0ea5e9;color:#fff;' },
  '360': { label: '360源', full: '360 宝库', badgeClass: 'badge-primary', colorStyle: 'background:#0ea5e9;color:#fff;' },
  winget: { label: 'Winget', full: 'Winget 微软', badgeClass: 'badge-gray', colorStyle: 'background:#a855f7;color:#fff;' },
  brew_cask: { label: 'Homebrew', full: 'Homebrew', badgeClass: 'badge-gray', colorStyle: 'background:#eab308;color:#000;' },
  brew: { label: 'Homebrew', full: 'Homebrew', badgeClass: 'badge-gray', colorStyle: 'background:#eab308;color:#000;' },
  all: { label: '全量源', full: '全量大盘', badgeClass: 'badge-warning', colorStyle: '' },
  manual: { label: '手工录入', full: '手工录入', badgeClass: 'badge-gray', colorStyle: '' }
};

function getSourceDisplayName(src) {
  const key = String(src || '').trim().toLowerCase();
  return (SOURCE_META[key] && SOURCE_META[key].full) || String(src || '').toUpperCase();
}

function formatAdminSourceTag(source) {
  const s = (source || '').trim();
  if (!s) return '';
  const meta = SOURCE_META[s.toLowerCase()];
  const label = meta ? meta.label : s;
  return `<span class="badge badge-gray" style="font-size: 0.66rem; padding: 0.1rem 0.38rem; opacity: 0.85;">${escapeHtml(label)}</span>`;
}

function cleanupAdminSessionState() {
  if (statsPollTimer) { clearInterval(statsPollTimer); statsPollTimer = null; }
  if (typeof syncProgressPollTimer !== 'undefined' && syncProgressPollTimer) {
    clearInterval(syncProgressPollTimer);
    syncProgressPollTimer = null;
  }
  if (typeof catalogSyncLogTimer !== 'undefined' && catalogSyncLogTimer) {
    clearInterval(catalogSyncLogTimer);
    catalogSyncLogTimer = null;
  }
  if (typeof catalogModalLogTimer !== 'undefined' && catalogModalLogTimer) {
    clearInterval(catalogModalLogTimer);
    catalogModalLogTimer = null;
  }
  if (typeof quietPostSyncRefreshTimer !== 'undefined' && quietPostSyncRefreshTimer) {
    clearTimeout(quietPostSyncRefreshTimer);
    quietPostSyncRefreshTimer = null;
  }
  if (activeUploadXHR) {
    try { activeUploadXHR.abort(); } catch (_) {}
    activeUploadXHR = null;
  }
  adminSoftwares = [];
  adminCategories = [];
  adminPackages = [];
  adminNotices = [];
  if (typeof syncProgressMap !== 'undefined') syncProgressMap.clear();
  if (typeof subscribedMap !== 'undefined') subscribedMap.clear();
  if (typeof selectedSyncSoftwareIds !== 'undefined') selectedSyncSoftwareIds.clear();
  if (typeof lastCatalogCacheData !== 'undefined') lastCatalogCacheData = null;
  if (typeof lastCatalogCacheKey !== 'undefined') lastCatalogCacheKey = '';
  try { localStorage.removeItem('softweb_token'); } catch (_) {}
}
window.cleanupAdminSessionState = cleanupAdminSessionState;

document.addEventListener('DOMContentLoaded', async () => {
  applyCronToUI('0 2 * * *');
  if (typeof bindAdminEvents === 'function') {
    bindAdminEvents();
  }

  // Check auth status
  try {
    await fetchAPI('/api/v1/auth/me');
  } catch (e) {
    cleanupAdminSessionState();
    window.location.href = '/login.html';
    return;
  }

  // 获取初始应当激活的 Tab (URL Hash 优先 > localStorage 缓存 > 默认 'software')
  const hashTab = window.location.hash.replace('#', '');
  let savedTab = '';
  try {
    savedTab = localStorage.getItem('softweb_admin_active_tab') || '';
  } catch (e) {}

  let initialTab = 'software';
  if (VALID_ADMIN_TABS.includes(hashTab)) {
    initialTab = hashTab;
  } else if (VALID_ADMIN_TABS.includes(savedTab)) {
    initialTab = savedTab;
  }

  switchTab(initialTab, null, true, false);

  await Promise.all([
    loadAdminRetentionConfig(),
    loadSyncStatus(),
    loadAdminCategories(),
    initialTab !== 'software' ? loadAdminSoftwares() : Promise.resolve(),
    initialTab !== 'packages' ? loadAdminPackages() : Promise.resolve(),
    initialTab !== 'notices' ? loadAdminNotices() : Promise.resolve()
  ]);

  // 仅当停留在「数据统计」页面时每 10 秒轮询刷新统计数字
  statsPollTimer = setInterval(() => {
    if (currentActiveTab === 'stats') loadStats();
  }, 10000);
});

window.addEventListener('hashchange', () => {
  const tab = window.location.hash.replace('#', '');
  if (VALID_ADMIN_TABS.includes(tab) && tab !== currentActiveTab) {
    switchTab(tab, null, false, false);
  }
});

async function handleLogout() {
  try {
    await fetchAPI('/api/v1/auth/logout', { method: 'POST' });
    cleanupAdminSessionState();
    showToast('已登出', 'success');
    setTimeout(() => { window.location.href = '/login.html'; }, 400);
  } catch (e) {
    cleanupAdminSessionState();
    window.location.href = '/login.html';
  }
}

function openChangePasswordModal() {
  document.getElementById('cpOldPass').value = '';
  document.getElementById('cpNewPass').value = '';
  document.getElementById('cpConfirmPass').value = '';
  document.getElementById('changePasswordModal').style.display = 'flex';
  document.getElementById('cpOldPass').focus();
}

async function handleChangePassword(e) {
  e.preventDefault();
  const oldPass = document.getElementById('cpOldPass').value;
  const newPass = document.getElementById('cpNewPass').value;
  const confirmPass = document.getElementById('cpConfirmPass').value;

  if (newPass !== confirmPass) {
    showToast('两次输入的新密码不一致', 'warning');
    return;
  }

  if (newPass === oldPass) {
    showToast('新密码不能与原密码相同', 'warning');
    return;
  }

  try {
    const res = await fetchAPI('/api/v1/admin/change-password', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        old_password: oldPass,
        new_password: newPass
      })
    });

    showToast(res.msg || '密码修改成功，请重新登录', 'success');
    closeModal('changePasswordModal');
    cleanupAdminSessionState();
    setTimeout(() => {
      window.location.href = '/login.html';
    }, 1200);
  } catch (err) {
    showToast(err.message || '密码修改失败', 'error');
  }
}

function switchTab(tabName, btn = null, force = false, updateHistory = true) {
  if (!VALID_ADMIN_TABS.includes(tabName)) {
    tabName = 'software';
  }

  if (currentActiveTab === tabName && !force) {
    return;
  }
  currentActiveTab = tabName;

  try {
    localStorage.setItem('softweb_admin_active_tab', tabName);
  } catch (e) {}

  if (updateHistory) {
    if (window.location.hash.replace('#', '') !== tabName) {
      if (history.pushState) {
        history.pushState(null, '', '#' + tabName);
      } else {
        window.location.hash = tabName;
      }
    }
  } else if (history.replaceState) {
    history.replaceState(null, '', '#' + tabName);
  }

  document.querySelectorAll('#adminTabs .tab-btn').forEach(b => b.classList.remove('active'));
  document.querySelectorAll('.tab-content').forEach(c => { c.style.display = 'none'; });

  if (btn) {
    btn.classList.add('active');
  } else {
    const targetBtn = document.querySelector(`#adminTabs [data-tab="${tabName}"]`);
    if (targetBtn) targetBtn.classList.add('active');
  }

  const targetContent = document.getElementById(`tab-${tabName}`);
  if (targetContent) targetContent.style.display = 'block';

  const ADMIN_STAGE_META = {
    software: ['软件管理', '管理局域网软件主体、平台归属与跨源合并策略'],
    packages: ['版本包上传与管理', '本地上传新建软件、维护历史版本包与 SHA256 校验'],
    health: ['本地文件健康体检', '扫描物理存储目录校验文件完整性并修复孤立记录'],
    categories: ['分类管理', '维护门户侧边栏软件分类与排序权重'],
    notices: ['公告管理', '配置门户首页顶部提示公告内容与发布状态'],
    sync: ['自动化同步大盘', '浏览各外部官方源目录、配置订阅及实时监控抓取进度'],
    stats: ['数据统计', '查看局域网软件资产规模、累计分发次数与本地物理存储占用'],
    logs: ['日志与审计中心', '查看局域网下载记录、自动同步任务与官方目录采集日志'],
    config: ['系统配置中心', '可视化修改自动调度频率、官方数据源开关、前台展示与通知策略']
  };
  const meta = ADMIN_STAGE_META[tabName] || ADMIN_STAGE_META.software;
  const stageTitleEl = document.getElementById('adminStageTitle');
  const stageSubEl = document.getElementById('adminStageSubtitle');
  if (stageTitleEl) stageTitleEl.innerText = meta[0];
  if (stageSubEl) stageSubEl.innerText = meta[1];

  if (tabName !== 'logs') {
    stopCatalogLogPolling();
  }
  if (tabName === 'packages') loadAdminPackages();
  if (tabName === 'categories') loadAdminCategories();
  if (tabName === 'notices') loadAdminNotices();
  if (tabName === 'software') loadAdminSoftwares();
  if (tabName === 'sync') loadSyncTab();
  if (tabName === 'stats') loadStats();
  if (tabName === 'logs') loadLogsTab();
  if (tabName === 'config') {
    switchConfigSubTab(currentConfigSubTab || 'sync', false);
    loadSystemConfig();
  } else {
    document.querySelectorAll('.config-sub-btn').forEach(b => b.classList.remove('active'));
  }
}

function switchConfigSubTab(subName, ensureConfigTab = true) {
  if (!VALID_CONFIG_SUBTABS.includes(subName)) {
    subName = 'sync';
  }
  currentConfigSubTab = subName;
  try {
    localStorage.setItem('softweb_admin_config_subtab', subName);
  } catch (e) {}

  if (ensureConfigTab && currentActiveTab !== 'config') {
    switchTab('config');
    return;
  }

  document.querySelectorAll('.config-subpane').forEach(pane => { pane.style.display = 'none'; });
  const targetPane = document.getElementById(`cfg-sub-${subName}`);
  if (targetPane) targetPane.style.display = 'block';

  document.querySelectorAll('.config-sub-btn').forEach(btn => {
    btn.classList.toggle('active', btn.getAttribute('data-config-sub') === subName);
  });
}

function appleIcon(name, size = 13) {
  const s = `width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"`;
  switch (name) {
    case 'download': return `<svg ${s}><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/></svg>`;
    case 'refresh': return `<svg ${s}><polyline points="23 4 23 10 17 10"/><path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10"/></svg>`;
    case 'pin': return `<svg ${s}><path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/></svg>`;
    case 'check': return `<svg ${s}><polyline points="20 6 9 17 4 12"/></svg>`;
    case 'alert': return `<svg ${s}><circle cx="12" cy="12" r="10"/><line x1="12" y1="8" x2="12" y2="12"/><line x1="12" y1="16" x2="12.01" y2="16"/></svg>`;
    case 'upload': return `<svg ${s}><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="17 8 12 3 7 8"/><line x1="12" y1="3" x2="12" y2="15"/></svg>`;
    case 'package': return `<svg ${s}><path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z"/><polyline points="3.27 6.96 12 12.01 20.73 6.96"/><line x1="12" y1="22.08" x2="12" y2="12"/></svg>`;
    case 'edit': return `<svg ${s}><path d="M11 4H4a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7"/><path d="M18.5 2.5a2.121 2.121 0 0 1 3 3L12 15l-4 1 1-4 9.5-9.5z"/></svg>`;
    case 'trash': return `<svg ${s}><path d="M3 6h18"/><path d="M19 6v14c0 1-1 2-2 2H7c-1 0-2-1-2-2V6"/><path d="M8 6V4c0-1 1-2 2-2h4c1 0 2 1 2 2v2"/></svg>`;
    case 'search': return `<svg ${s}><circle cx="11" cy="11" r="8"/><path d="m21 21-4.3-4.3"/></svg>`;
    case 'link': return `<svg ${s}><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>`;
    default: return '';
  }
}

function toggleClearSearchBtn(inputId, btnId) {
  const inp = document.getElementById(inputId);
  const btn = document.getElementById(btnId);
  if (btn) btn.style.display = (inp && inp.value.trim()) ? 'inline-flex' : 'none';
}

function clearSearchInputValue(inputId, btnId, callback) {
  const inp = document.getElementById(inputId);
  if (inp) {
    inp.value = '';
    inp.focus();
  }
  toggleClearSearchBtn(inputId, btnId);
  if (typeof callback === 'function') callback();
}

function closeModal(id) {
  if (id === 'uploadPackageModal' && activeUploadXHR) {
    try { activeUploadXHR.abort(); } catch (_) {}
    activeUploadXHR = null;
    const submitBtn = document.getElementById('submitPkgBtn');
    if (submitBtn) submitBtn.disabled = false;
  }
  const el = document.getElementById(id);
  if (el) el.style.display = 'none';
}

async function loadStats() {
  try {
    const res = await fetchAPI('/api/v1/admin/stats');
    const s = res.data;
    if (s) {
      document.getElementById('statSoftwareCount').innerText = s.software_count;
      const activeSub = document.getElementById('statActiveSoftwareSub');
      if (activeSub) activeSub.innerText = `前台: ${s.active_software_count || 0}`;

      document.getElementById('statPackageCount').innerText = s.package_count;
      const normalSub = document.getElementById('statNormalPackageSub');
      if (normalSub) normalSub.innerText = `正常: ${s.normal_package_count || 0}`;

      document.getElementById('statCategoryCount').innerText = s.category_count;
      document.getElementById('statTotalDownloads').innerText = s.total_downloads;
      document.getElementById('statTotalSize').innerText = s.total_size_str;
    }
  } catch (err) {
    console.error('Stats error:', err);
  }
}

async function loadAdminRetentionConfig() {
  try {
    const res = await fetchAPI('/api/v1/admin/config');
    const c = res?.data;
    if (c) {
      adminRetentionConfig.keepVersionsDefault = Number(c.sync?.keep_versions_default) > 0 ? Number(c.sync.keep_versions_default) : 3;
      const dl = c.portal?.display_versions_limit;
      adminRetentionConfig.displayVersionsLimit = (dl !== undefined && dl !== null) ? Number(dl) : 3;
      if (currentActiveTab === 'packages') renderAdminPackageTable();
    }
  } catch (e) {
    console.warn('loadAdminRetentionConfig error:', e);
  }
}

