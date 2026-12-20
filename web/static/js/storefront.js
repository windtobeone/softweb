// SoftWeb Portal Storefront Main Script (List View, Navigation, Notices, Filters)

let allSoftwares = [];
let visiblePlatforms = ['Windows', 'macOS'];
let currentView = 'all'; // 'all' | 'category'
let currentCategoryId = 0;
let currentCategoryName = '全部软件';
let currentPlatform = '';
let searchKeyword = '';
let activeSoftwareId = 0;
let currentSoftwareDetail = null;
let selectedDetailOSFilter = 'all';
let detailRequestSeq = 0;
let detailAbortController = null;

const PLATFORM_PREF_KEY = 'softweb_selected_platform';

let activeNotices = [];
let activeNoticeIndex = 0;
let noticeRotateTimer = null;
let noticePaused = false;

function renderSkeletons() {
  const grid = document.getElementById('softwareGrid');
  if (!grid) return;
  let html = '';
  for (let i = 0; i < 6; i++) {
    html += `
      <div class="app-row" style="cursor: default;">
        <div class="skeleton" style="width: 3.85rem; height: 3.85rem; border-radius: 0.95rem; flex-shrink: 0;"></div>
        <div style="flex: 1; min-width: 0;">
          <div class="skeleton mb-2" style="width: 52%; height: 1rem;"></div>
          <div class="skeleton mb-2" style="width: 82%; height: 0.78rem;"></div>
          <div class="skeleton" style="width: 38%; height: 0.68rem;"></div>
        </div>
        <div class="skeleton" style="width: 4.35rem; height: 2rem; border-radius: 9999px;"></div>
      </div>
    `;
  }
  grid.innerHTML = html;
}

function bindStorefrontEvents() {
  const brandLink = document.getElementById('brandHomeLink');
  if (brandLink) {
    brandLink.addEventListener('click', handleBrandClick);
  }

  document.querySelectorAll('[data-action="toggle-theme"]').forEach((btn) => {
    btn.addEventListener('click', toggleTheme);
  });

  const clearBtn = document.getElementById('clearSearchBtn');
  if (clearBtn) {
    clearBtn.addEventListener('click', clearSearch);
  }

  const resetBtn = document.getElementById('resetFiltersBtn');
  if (resetBtn) {
    resetBtn.addEventListener('click', clearSearch);
  }

  const allTabBtn = document.getElementById('allSoftwaresTabBtn');
  if (allTabBtn) {
    allTabBtn.addEventListener('click', () => selectAllSoftwares(allTabBtn));
  }

  const noticeBanner = document.getElementById('noticeBanner');
  if (noticeBanner) {
    noticeBanner.addEventListener('mouseenter', () => { noticePaused = true; });
    noticeBanner.addEventListener('mouseleave', () => { noticePaused = false; });
    noticeBanner.addEventListener('click', (e) => {
      const stepBtn = e.target.closest('[data-notice-step]');
      if (stepBtn) {
        stepNotice(parseInt(stepBtn.dataset.noticeStep || '0', 10));
        return;
      }
      if (e.target.closest('#noticeCloseBtn')) {
        dismissNotice();
      }
    });
  }

  const platformControl = document.getElementById('platformControl');
  if (platformControl) {
    platformControl.addEventListener('click', (e) => {
      const btn = e.target.closest('.segment-btn[data-platform]');
      if (!btn) return;
      selectPlatform(btn.dataset.platform, btn);
    });
  }

  const detailBackBtn = document.getElementById('detailBackBtn');
  if (detailBackBtn) {
    detailBackBtn.addEventListener('click', backToList);
  }

  const detailFilterBar = document.getElementById('detailVersionSelectorBar');
  if (detailFilterBar) {
    detailFilterBar.addEventListener('click', (e) => {
      const btn = e.target.closest('.version-chip-btn[data-os-key]');
      if (!btn) return;
      selectDetailOSFilter(btn.dataset.osKey);
    });
  }
}

document.addEventListener('DOMContentLoaded', async () => {
  bindStorefrontEvents();
  renderSkeletons();

  window.addEventListener('keydown', (e) => {
    if ((e.key === '/' && document.activeElement.tagName !== 'INPUT' && document.activeElement.tagName !== 'TEXTAREA') ||
        ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k')) {
      e.preventDefault();
      const input = document.getElementById('searchInput');
      if (input) {
        input.focus();
        input.select();
      }
    } else if (e.key === 'Escape' && document.activeElement.id === 'searchInput') {
      clearSearch();
      document.getElementById('searchInput').blur();
    }
  });

  const searchInput = document.getElementById('searchInput');
  if (searchInput) {
    searchInput.addEventListener('input', (e) => {
      searchKeyword = e.target.value.trim().toLowerCase();
      const clearBtn = document.getElementById('clearSearchBtn');
      if (clearBtn) clearBtn.style.display = searchKeyword ? 'inline-block' : 'none';
      if (activeSoftwareId > 0) {
        showListStage();
      } else {
        renderSoftwares();
      }
    });
  }

  window.addEventListener('popstate', () => {
    const idParam = parseInt(new URLSearchParams(window.location.search).get('id') || '0', 10);
    if (idParam > 0) {
      openSoftwareDetail(idParam, { skipHistory: true });
    } else {
      showListStage({ skipHistory: true });
    }
  });

  renderPlatformControl();
  const initId = parseInt(new URLSearchParams(window.location.search).get('id') || '0', 10);
  if (initId > 0) {
    openSoftwareDetail(initId, { skipHistory: true });
  }
  await Promise.all([loadPortalConfig(), loadNotices(), loadCategories(), loadSoftwares()]);
  updateCategoryCounts();
  renderSoftwares();
});

function detectVisitorPlatform() {
  const ua = navigator.userAgent || '';
  if (/Mac OS X|Macintosh/i.test(ua)) return 'macOS';
  if (/Windows/i.test(ua)) return 'Windows';
  if (/Linux|X11/i.test(ua) && !/Android/i.test(ua)) return 'Linux';
  return null;
}

function resolveDefaultPlatform() {
  const savedPref = sessionStorage.getItem(PLATFORM_PREF_KEY);
  if (savedPref && visiblePlatforms.includes(savedPref)) {
    return savedPref;
  }
  const detected = detectVisitorPlatform();
  if (detected && visiblePlatforms.includes(detected)) {
    return detected;
  }
  return visiblePlatforms.length > 0 ? visiblePlatforms[0] : '';
}

async function loadPortalConfig() {
  try {
    const res = await fetchAPI('/api/v1/portal/config');
    if (res.data && Array.isArray(res.data.visible_platforms)) {
      visiblePlatforms = res.data.visible_platforms;
    }
  } catch (err) {
    console.error('Failed to load portal config:', err);
  }
  currentPlatform = resolveDefaultPlatform();
  renderPlatformControl();
}

function renderPlatformControl() {
  const container = document.getElementById('platformControl');
  if (!container) return;

  if (!currentPlatform || !visiblePlatforms.includes(currentPlatform)) {
    currentPlatform = resolveDefaultPlatform();
  }

  container.style.display = visiblePlatforms.length === 0 ? 'none' : 'inline-flex';
  container.innerHTML = visiblePlatforms.map(p => `
    <button type="button" class="segment-btn ${currentPlatform === p ? 'active' : ''}" data-platform="${escapeHtml(p)}">${escapeHtml(p)}</button>
  `).join('');
}

function isSoftwareVisible(sw) {
  const plats = Array.isArray(sw.platforms) ? sw.platforms : [];
  if (plats.length === 0) return visiblePlatforms.length > 0;
  return plats.some(p => p === 'All' || visiblePlatforms.includes(p));
}

function getVisibleSoftwares() {
  return allSoftwares.filter(isSoftwareVisible);
}

function getPlatformFilteredSoftwares() {
  const visibleList = getVisibleSoftwares();
  if (!currentPlatform) return visibleList;
  return visibleList.filter(sw =>
    Array.isArray(sw.platforms) && (sw.platforms.includes(currentPlatform) || sw.platforms.includes('All'))
  );
}

function stopNoticeRotation() {
  if (noticeRotateTimer) {
    clearInterval(noticeRotateTimer);
    noticeRotateTimer = null;
  }
}

function dismissNotice() {
  stopNoticeRotation();
  const banner = document.getElementById('noticeBanner');
  if (banner) banner.style.display = 'none';
}

function handleBrandClick(e) {
  if (e && (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey || e.button !== 0)) return;
  if (e) e.preventDefault();
  clearSearch();
}

function clearSearch() {
  searchKeyword = '';
  currentView = 'all';
  currentCategoryId = 0;
  currentCategoryName = '全部软件';

  const input = document.getElementById('searchInput');
  if (input) input.value = '';
  const clearBtn = document.getElementById('clearSearchBtn');
  if (clearBtn) clearBtn.style.display = 'none';

  document.querySelectorAll('.sidebar-item').forEach(b => {
    b.classList.toggle('active', b.dataset.view === 'all');
  });

  updateCategoryCounts();
  if (activeSoftwareId > 0) {
    showListStage();
  } else {
    renderSoftwares();
  }
}

function renderActiveNotice(animate = false) {
  const banner = document.getElementById('noticeBanner');
  const content = document.getElementById('noticeContent');
  const pager = document.getElementById('noticePager');
  const counter = document.getElementById('noticeCounter');
  if (!banner || !content || activeNotices.length === 0) return;

  const idx = ((activeNoticeIndex % activeNotices.length) + activeNotices.length) % activeNotices.length;
  activeNoticeIndex = idx;

  if (animate) {
    content.style.opacity = '0.25';
    setTimeout(() => {
      content.innerText = activeNotices[idx];
      content.style.opacity = '1';
    }, 120);
  } else {
    content.innerText = activeNotices[idx];
    content.style.opacity = '1';
  }

  if (pager && counter) {
    if (activeNotices.length > 1) {
      pager.style.display = 'inline-flex';
      counter.textContent = `${idx + 1} / ${activeNotices.length}`;
    } else {
      pager.style.display = 'none';
    }
  }
  banner.style.display = 'flex';
}

function startNoticeRotation() {
  stopNoticeRotation();
  if (activeNotices.length <= 1) return;
  noticeRotateTimer = setInterval(() => {
    if (!noticePaused) {
      activeNoticeIndex = (activeNoticeIndex + 1) % activeNotices.length;
      renderActiveNotice(true);
    }
  }, 5000);
}

function stepNotice(delta) {
  if (activeNotices.length <= 1) return;
  activeNoticeIndex = (activeNoticeIndex + delta + activeNotices.length) % activeNotices.length;
  renderActiveNotice(true);
  startNoticeRotation();
}

async function loadNotices() {
  try {
    const res = await fetchAPI('/api/v1/notice/list');
    activeNotices = (res.data || [])
      .map(n => (n.content || '').trim())
      .filter(Boolean);
    activeNoticeIndex = 0;

    if (activeNotices.length > 0) {
      renderActiveNotice(false);
      startNoticeRotation();
    } else {
      stopNoticeRotation();
      const banner = document.getElementById('noticeBanner');
      if (banner) banner.style.display = 'none';
    }
  } catch (err) {
    console.error('Failed to load notices:', err);
  }
}

async function loadCategories() {
  try {
    const res = await fetchAPI('/api/v1/category/list');
    if (res.data) {
      const tabs = document.getElementById('categoryTabs');
      res.data.forEach(cat => {
        const btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'sidebar-item';
        btn.dataset.view = 'category';
        btn.dataset.id = cat.id;
        btn.dataset.name = cat.name;
        btn.innerHTML = `
          <span class="sidebar-item-left">
            <svg class="sidebar-item-icon" fill="none" stroke="currentColor" stroke-width="2" viewBox="0 0 24 24">
              <path stroke-linecap="round" stroke-linejoin="round" d="M3 7a2 2 0 012-2h4l2 2h8a2 2 0 012 2v8a2 2 0 01-2 2H5a2 2 0 01-2-2V7z"/>
            </svg>
            <span style="overflow:hidden;text-overflow:ellipsis;">${escapeHtml(cat.name)}</span>
          </span>
          <span class="sidebar-item-count" id="count-cat-${cat.id}">0</span>
        `;
        btn.addEventListener('click', () => selectCategory(cat.id, cat.name, btn));
        tabs.appendChild(btn);
      });
    }
  } catch (err) {
    console.error('Failed to load categories:', err);
  }
}

function selectAllSoftwares(btn) {
  currentView = 'all';
  currentCategoryId = 0;
  currentCategoryName = '全部软件';
  document.querySelectorAll('.sidebar-item').forEach(b => b.classList.remove('active'));
  if (btn) btn.classList.add('active');
  updateCategoryCounts();
  if (activeSoftwareId > 0) {
    showListStage();
  } else {
    renderSoftwares();
  }
}

function selectCategory(id, name, btn) {
  currentView = 'category';
  currentCategoryId = id;
  currentCategoryName = name;
  document.querySelectorAll('.sidebar-item').forEach(b => b.classList.remove('active'));
  btn.classList.add('active');
  if (activeSoftwareId > 0) {
    showListStage();
  } else {
    renderSoftwares();
  }
}

function selectPlatform(platform, btn) {
  currentPlatform = platform;
  sessionStorage.setItem(PLATFORM_PREF_KEY, platform);
  document.querySelectorAll('#platformControl .segment-btn').forEach(b => b.classList.remove('active'));
  btn.classList.add('active');
  updateCategoryCounts();
  if (activeSoftwareId > 0) {
    showListStage();
  } else {
    renderSoftwares();
  }
}

async function loadSoftwares() {
  try {
    const res = await fetchAPI('/api/v1/software/list');
    allSoftwares = res.data || [];
    updateCategoryCounts();
    renderSoftwares();
  } catch (err) {
    showToast('加载软件列表失败: ' + err.message, 'error');
  }
}

function updateCategoryCounts() {
  const platList = getPlatformFilteredSoftwares();
  const allCountEl = document.getElementById('count-all');
  if (allCountEl) allCountEl.innerText = platList.length;

  const catCounts = {};
  platList.forEach(sw => {
    catCounts[sw.category_id] = (catCounts[sw.category_id] || 0) + 1;
  });

  document.querySelectorAll('#categoryTabs .sidebar-item').forEach(tab => {
    const id = parseInt(tab.dataset.id, 10);
    if (!id) return;
    const count = catCounts[id] || 0;
    const countEl = document.getElementById(`count-cat-${id}`);
    if (countEl) countEl.innerText = count;
    tab.style.display = (count === 0 && currentCategoryId !== id) ? 'none' : 'inline-flex';
  });
}

function getCleanInitials(name) {
  if (!name) return 'SW';
  const cleaned = name.replace(/^[.\-_()[\]{}<>\s]+/, '');
  if (cleaned.length === 0) return 'SW';
  return cleaned.substring(0, 2).toUpperCase();
}

function getAvatarGradient(name) {
  const gradients = [
    'linear-gradient(145deg, #007aff, #38bdf8)',
    'linear-gradient(145deg, #5856d6, #af52de)',
    'linear-gradient(145deg, #34c759, #10b981)',
    'linear-gradient(145deg, #ff9500, #ff5e3a)',
    'linear-gradient(145deg, #ff2d55, #ff3b30)',
    'linear-gradient(145deg, #0ea5e9, #2563eb)'
  ];
  let hash = 0;
  for (let i = 0; i < (name || '').length; i++) hash = (hash * 31 + name.charCodeAt(i)) >>> 0;
  return gradients[hash % gradients.length];
}

function buildSquircleIcon(sw, sizeCss, radiusCss, fontSizeCss) {
  const initials = getCleanInitials(sw.name);
  const bgGrad = getAvatarGradient(sw.name);
  const safeIcon = sanitizeUrl(sw.icon, true);
  if (safeIcon) {
    return `<img src="${escapeHtml(safeIcon)}" alt="${escapeHtml(sw.name)}" data-fallback-initials="${escapeHtml(initials)}" data-fallback-bg="${escapeHtml(bgGrad)}" data-fallback-font="${escapeHtml(fontSizeCss)}">`;
  }
  return `<div style="width:100%;height:100%;background:${bgGrad};color:#fff;display:flex;align-items:center;justify-content:center;font-size:${fontSizeCss};font-weight:700;">${escapeHtml(initials)}</div>`;
}

function renderSoftwares() {
  const grid = document.getElementById('softwareGrid');
  const emptyState = document.getElementById('emptyState');
  const titleEl = document.getElementById('currentViewTitle');
  const summaryEl = document.getElementById('totalResultSummary');
  const headingEl = document.getElementById('listSectionHeading');
  const listHeadingRow = document.getElementById('listHeadingRow');

  if (titleEl) titleEl.innerText = currentCategoryName;

  const platList = getPlatformFilteredSoftwares();

  const filtered = platList.filter(sw => {
    const matchCategory = currentCategoryId === 0 || sw.category_id === currentCategoryId;
    const matchSearch = !searchKeyword ||
      PinyinUtil.match(sw.name, searchKeyword) ||
      PinyinUtil.match(sw.desc, searchKeyword) ||
      PinyinUtil.match(sw.category_name, searchKeyword) ||
      (sw.latest_ver && sw.latest_ver.toLowerCase().includes(searchKeyword)) ||
      (sw.remark && PinyinUtil.match(sw.remark, searchKeyword));
    return matchCategory && matchSearch;
  });

  if (summaryEl) {
    const platLabel = currentPlatform || '当前平台';
    summaryEl.innerText = filtered.length !== platList.length
      ? `${platLabel} · 显示 ${filtered.length} 款（本平台共 ${platList.length} 款）`
      : `${platLabel} · 共 ${platList.length} 款应用`;
  }

  if (headingEl) {
    if (searchKeyword) headingEl.innerText = '搜索结果';
    else if (currentView === 'category') headingEl.innerText = `${currentCategoryName}列表`;
    else headingEl.innerText = '应用列表';
  }

  grid.innerHTML = '';

  if (filtered.length === 0) {
    grid.style.display = 'none';
    listHeadingRow.style.display = 'none';
    emptyState.style.display = 'block';
    const descEl = document.getElementById('emptyStateDesc');
    if (descEl) {
      descEl.innerText = searchKeyword
        ? `未找到与「${searchKeyword}」相关的软件，请尝试精简关键词`
        : '当前分类或系统平台下暂无可用安装包';
    }
    return;
  }

  listHeadingRow.style.display = 'flex';
  grid.style.display = 'grid';
  emptyState.style.display = 'none';

  filtered.forEach((sw) => {
    const row = document.createElement('div');
    row.className = 'app-row';
    row.addEventListener('click', (e) => {
      if (e.target.closest('a') || e.target.closest('button')) return;
      openSoftwareDetail(sw.id);
    });

    const nameHTML = PinyinUtil.highlight(sw.name, searchKeyword);
    const descHTML = PinyinUtil.highlight(sw.desc || '暂无简介，点击查看详情与安装包校验信息', searchKeyword);

    const sizeHTML = sw.latest_size ? `<span>${escapeHtml(sw.latest_size)}</span><span>&bull;</span>` : '';
    const dlText = (sw.download_count && sw.download_count > 0)
      ? `${sw.download_count} 次下载`
      : '本地已就绪';

    row.innerHTML = `
      <div class="squircle-icon">${buildSquircleIcon(sw, '3.85rem', '0.95rem', '1.25rem')}</div>
      <div class="app-row-info">
        <div class="app-row-title-line">
          <a href="/?id=${encodeURIComponent(sw.id)}" class="app-row-title" data-open-detail="${Number(sw.id)}" title="${escapeHtml(sw.name)}">${nameHTML}</a>
          <span class="app-ver-tag">${escapeHtml(sw.latest_ver || '1.0')}</span>
        </div>
        <div class="app-row-desc" title="${escapeHtml(sw.desc || '')}">${descHTML}</div>
        <div class="app-row-meta">
          <span>${escapeHtml(sw.category_name || '常用工具')}</span>
          <span>&bull;</span>
          ${sizeHTML}
          <span>${escapeHtml(dlText)}</span>
        </div>
      </div>
      <a href="/?id=${encodeURIComponent(sw.id)}" class="get-pill-btn" data-open-detail="${Number(sw.id)}">下载</a>
    `;
    row.querySelectorAll('[data-open-detail]').forEach(link => {
      link.addEventListener('click', (e) => {
        if (!e.ctrlKey && !e.metaKey && !e.shiftKey && e.button === 0) {
          e.preventDefault();
          openSoftwareDetail(sw.id);
        }
      });
    });
    hydrateFallbackImages(row);
    grid.appendChild(row);
  });
}

