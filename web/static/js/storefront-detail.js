// SoftWeb Portal Inline Software Detail Stage

function normalizePkgOS(os) {
  const o = (os || '').toLowerCase();
  if (o.includes('mac') || o.includes('darwin')) return 'macOS';
  if (o.includes('win')) return 'Windows';
  if (o.includes('linux')) return 'Linux';
  return 'All';
}

function getDetailArchBadge(arch) {
  if (!arch) return '<span class="badge badge-gray">通用</span>';
  const a = arch.toLowerCase();
  if (a.includes('arm') || a.includes('apple') || a.includes('m1') || a.includes('m2') || a.includes('m3')) {
    return `<span class="badge badge-purple">${escapeHtml(arch)}</span>`;
  }
  if (a.includes('x64') || a.includes('amd64') || a.includes('x86_64')) {
    return `<span class="badge badge-info">${escapeHtml(arch)}</span>`;
  }
  return `<span class="badge badge-gray">${escapeHtml(arch)}</span>`;
}

function getDetailOSBadge(os) {
  if (!os) return '<span class="badge badge-gray">通用</span>';
  const o = os.toLowerCase();
  if (o.includes('mac') || o.includes('darwin')) return '<span class="badge badge-purple">macOS</span>';
  if (o.includes('win')) return '<span class="badge badge-primary">Windows</span>';
  if (o.includes('linux')) return '<span class="badge badge-warning">Linux</span>';
  return `<span class="badge badge-gray">${escapeHtml(os)}</span>`;
}

function showListStage(opts = {}) {
  detailRequestSeq++;
  if (detailAbortController) {
    detailAbortController.abort();
    detailAbortController = null;
  }
  activeSoftwareId = 0;
  currentSoftwareDetail = null;
  document.title = 'SoftWeb App Store - 局域网软件分发中心';
  const listStage = document.getElementById('listStageView');
  const detailStage = document.getElementById('detailStageView');
  if (detailStage) detailStage.style.display = 'none';
  if (listStage) listStage.style.display = 'block';

  if (!opts.skipHistory && new URLSearchParams(window.location.search).has('id')) {
    history.pushState({}, '', '/');
  }
  renderSoftwares();
  window.scrollTo({ top: 0, behavior: 'instant' });
}

function backToList() {
  showListStage();
}

async function openSoftwareDetail(id, opts = {}) {
  const targetId = parseInt(id, 10);
  if (!targetId) return;

  const reqSeq = ++detailRequestSeq;
  if (detailAbortController) {
    detailAbortController.abort();
  }
  detailAbortController = new AbortController();
  activeSoftwareId = targetId;
  selectedDetailOSFilter = 'all';

  const listStage = document.getElementById('listStageView');
  const detailStage = document.getElementById('detailStageView');
  const loadingEl = document.getElementById('detailLoadingState');
  const bodyEl = document.getElementById('detailLoadedBody');
  const backTextEl = document.getElementById('detailBackText');

  if (backTextEl) {
    backTextEl.innerText = searchKeyword ? '返回搜索结果' : `返回${currentCategoryName || '全部软件'}`;
  }
  if (listStage) listStage.style.display = 'none';
  if (detailStage) detailStage.style.display = 'block';
  if (loadingEl) loadingEl.style.display = 'block';
  if (bodyEl) bodyEl.style.display = 'none';

  if (!opts.skipHistory && window.location.search !== `?id=${targetId}`) {
    history.pushState({ softwareId: targetId }, '', `/?id=${targetId}`);
  }
  window.scrollTo({ top: 0, behavior: 'instant' });

  try {
    const res = await fetchAPI(`/api/v1/software/detail?id=${targetId}`, { signal: detailAbortController.signal });
    if (reqSeq !== detailRequestSeq || activeSoftwareId !== targetId) return;
    const sw = res.data;
    if (!sw) throw new Error('未获取到软件信息');

    currentSoftwareDetail = sw;
    document.title = `${sw.name} - SoftWeb App Store`;
    document.getElementById('detailName').innerText = sw.name;
    document.getElementById('detailCategory').innerText = sw.category_name || '默认分类';
    document.getElementById('detailLatestVer').innerText = `v${(sw.latest_ver || '1.0').replace(/^v/i, '')}`;
    document.getElementById('detailInfoVersion').innerText = sw.latest_ver || '1.0';
    document.getElementById('detailDownloads').innerText = sw.download_count > 0 ? `${sw.download_count} 次` : '首发收录';
    document.getElementById('detailUpdateTime').innerText = (sw.update_time || '-').substring(0, 10);
    document.getElementById('detailDesc').innerText = sw.desc || '暂无详细描述';

    const remarkSec = document.getElementById('detailRemarkSection');
    if (sw.remark) {
      document.getElementById('detailRemark').innerText = sw.remark;
      remarkSec.style.display = 'block';
    } else {
      remarkSec.style.display = 'none';
    }

    const shareBtn = document.getElementById('detailShareLinkBtn');
    if (shareBtn) {
      shareBtn.style.display = 'inline-flex';
      shareBtn.onclick = (e) => copySharePageLink(e, sw.id, sw.name);
    }

    const iconContainer = document.getElementById('detailIconContainer');
    const initials = getCleanInitials(sw.name);
    const bgGrad = getAvatarGradient(sw.name);
    const safeIcon = sanitizeUrl(sw.icon, true);
    if (safeIcon) {
      iconContainer.innerHTML = `<img src="${escapeHtml(safeIcon)}" alt="${escapeHtml(sw.name)}" data-fallback-initials="${escapeHtml(initials)}" data-fallback-bg="${escapeHtml(bgGrad)}" data-fallback-font="2rem">`;
      hydrateFallbackImages(iconContainer);
    } else {
      iconContainer.innerHTML = `<div style="width:100%;height:100%;background:${bgGrad};color:#fff;display:flex;align-items:center;justify-content:center;font-size:2rem;font-weight:700;">${escapeHtml(initials)}</div>`;
    }

    const tbody = document.getElementById('detailPackageTableBody');
    const noPkgs = document.getElementById('detailNoPackagesMsg');
    const quickDl = document.getElementById('detailQuickDownloadBtnContainer');
    const summaryBadge = document.getElementById('detailVersionSummaryBadge');
    const filterBar = document.getElementById('detailVersionSelectorBar');
    tbody.innerHTML = '';

    if (!sw.packages || sw.packages.length === 0) {
      document.getElementById('detailInfoSize').innerText = '-';
      quickDl.innerHTML = '';
      summaryBadge.style.display = 'none';
      filterBar.style.display = 'none';
      noPkgs.style.display = 'block';
      renderDetailChangelogs(sw);
    } else {
      noPkgs.style.display = 'none';
      const visitorOS = detectVisitorPlatform();
      const latestPkg = (visitorOS && sw.packages.find(p => normalizePkgOS(p.os) === visitorOS)) || sw.packages[0];
      document.getElementById('detailInfoVersion').innerText = latestPkg.version || sw.latest_ver || '1.0';
      document.getElementById('detailInfoSize').innerText = latestPkg.size || '-';
      quickDl.innerHTML = `
        <a href="/api/v1/package/local-download?package_id=${encodeURIComponent(latestPkg.id)}" class="apple-btn-primary">
          <span>下载最新版本</span> <span style="opacity: 0.85; font-size: 0.78rem;">(${escapeHtml(latestPkg.version)})</span>
        </a>
      `;
      renderDetailOSSummary(sw);
      renderDetailPackagesTable(sw);
      renderDetailChangelogs(sw);
    }

    if (loadingEl) loadingEl.style.display = 'none';
    if (bodyEl) bodyEl.style.display = 'block';
  } catch (err) {
    if (err && err.name === 'AbortError') return;
    if (reqSeq !== detailRequestSeq || activeSoftwareId !== targetId) return;
    showToast('加载软件详情失败: ' + err.message, 'error');
    showListStage();
  }
}

function renderDetailOSSummary(sw) {
  const seenVer = new Set();
  const seenOS = [];
  (sw.packages || []).forEach(p => {
    const v = (p.version || '').trim();
    if (v) seenVer.add(v);
    const norm = normalizePkgOS(p.os);
    if (norm !== 'All' && !seenOS.includes(norm)) seenOS.push(norm);
  });

  const badge = document.getElementById('detailVersionSummaryBadge');
  const bar = document.getElementById('detailVersionSelectorBar');

  if (badge && seenVer.size > 0) {
    const totalKept = sw.total_versions_count || seenVer.size;
    badge.innerText = totalKept > seenVer.size
      ? `展示最新 ${seenVer.size} 个版本（后台共保留 ${totalKept} 个历史版本）`
      : `共 ${seenVer.size} 个可用版本`;
    badge.style.display = 'inline-flex';
  }

  if (bar && seenOS.length >= 2) {
    const items = [{ key: 'all', label: `全部系统 (${sw.packages.length})` }];
    seenOS.forEach(osName => {
      const cnt = sw.packages.filter(p => normalizePkgOS(p.os) === osName).length;
      items.push({ key: osName, label: `${osName} (${cnt})` });
    });
    bar.innerHTML = items.map(it => `
      <button type="button" class="version-chip-btn ${selectedDetailOSFilter === it.key ? 'active' : ''}" data-os-key="${escapeHtml(it.key)}">${escapeHtml(it.label)}</button>
    `).join('');
    bar.style.display = 'flex';
  } else if (bar) {
    bar.style.display = 'none';
  }
}

function selectDetailOSFilter(osKey) {
  selectedDetailOSFilter = osKey;
  if (!currentSoftwareDetail) return;
  renderDetailOSSummary(currentSoftwareDetail);
  renderDetailPackagesTable(currentSoftwareDetail);
}

function renderDetailPackagesTable(sw) {
  const tbody = document.getElementById('detailPackageTableBody');
  tbody.innerHTML = '';

  const pkgsToShow = selectedDetailOSFilter === 'all'
    ? sw.packages
    : sw.packages.filter(p => normalizePkgOS(p.os) === selectedDetailOSFilter);

  pkgsToShow.forEach(pkg => {
    const tr = document.createElement('tr');
    const shortSHA = pkg.sha256 ? `${pkg.sha256.substring(0, 8)}...${pkg.sha256.substring(pkg.sha256.length - 8)}` : '-';
    tr.innerHTML = `
      <td>${getTagBadge(pkg.tag_type)}</td>
      <td><b class="font-mono" style="color: var(--apple-blue);">${escapeHtml(pkg.version)}</b></td>
      <td>${getDetailOSBadge(pkg.os)}</td>
      <td>${getDetailArchBadge(pkg.arch)}</td>
      <td class="font-mono text-xs font-medium">${escapeHtml(pkg.size || '-')}</td>
      <td>
        <button type="button" class="sha-pill-btn" data-copy-sha="${escapeHtml(pkg.sha256 || '')}" title="点击复制完整校验码: ${escapeHtml(pkg.sha256 || '')}">
          <svg width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="9" width="13" height="13" rx="2" ry="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>
          <span>${escapeHtml(shortSHA)}</span>
        </button>
      </td>
      <td class="text-xs font-mono" style="color: var(--apple-text-secondary);">${escapeHtml((pkg.publish_time || '-').substring(0, 10))}</td>
      <td style="text-align: center; white-space: nowrap;">
        <div class="flex items-center justify-center gap-1.5">
          <a href="/api/v1/package/local-download?package_id=${encodeURIComponent(pkg.id)}" class="row-get-btn" title="高速下载安装包">下载</a>
          <button type="button" class="row-icon-btn" data-copy-pkg-link="1" title="复制文件下载直链">
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>
          </button>
        </div>
      </td>
    `;
    const shaBtn = tr.querySelector('[data-copy-sha]');
    if (shaBtn) {
      shaBtn.addEventListener('click', () => copySHA256(pkg.sha256 || '', shaBtn));
    }
    const copyLinkBtn = tr.querySelector('[data-copy-pkg-link]');
    if (copyLinkBtn) {
      copyLinkBtn.addEventListener('click', (e) => copyPackageDownloadLink(e, String(pkg.id), sw.name || '', pkg.version || ''));
    }
    tbody.appendChild(tr);
  });
}

function renderDetailChangelogs(sw) {
  const logs = [];
  (sw.packages || []).forEach(pkg => {
    if (pkg.changelog) {
      logs.push({
        version: pkg.version,
        publish_time: pkg.publish_time,
        changelog: pkg.changelog,
        tag_type: pkg.tag_type
      });
    }
  });
  const changelogCard = document.getElementById('detailChangelogCard');
  const timeline = document.getElementById('detailChangelogTimeline');
  if (logs.length > 0) {
    timeline.innerHTML = '';
    logs.forEach(logItem => {
      const itemDiv = document.createElement('div');
      itemDiv.className = 'changelog-card';
      itemDiv.innerHTML = `
        <div class="flex items-center gap-2 mb-2">
          <span class="font-bold text-sm">版本 ${escapeHtml(logItem.version)}</span>
          ${getTagBadge(logItem.tag_type)}
          <span class="text-xs font-mono" style="color: var(--apple-text-secondary); margin-left: auto;">${escapeHtml(logItem.publish_time || '')}</span>
        </div>
        <div class="text-xs leading-relaxed" style="white-space: pre-wrap; color: var(--apple-text-secondary);">${escapeHtml(logItem.changelog)}</div>
      `;
      timeline.appendChild(itemDiv);
    });
    changelogCard.style.display = 'block';
  } else {
    changelogCard.style.display = 'none';
  }
}

function copyPackageDownloadLink(e, packageId, softwareName, version) {
  if (e) { e.stopPropagation(); e.preventDefault(); }
  const url = `${window.location.origin}/api/v1/package/local-download?package_id=${packageId}`;
  copyToClipboard(url).then(() => {
    showToast(`已复制 [${softwareName} v${version}] 的安装包下载直链！`, 'success');
  }).catch(() => {
    showToast(`文件直链: ${url}`, 'info');
  });
}

function copySharePageLink(e, softwareId, softwareName) {
  if (e) { e.stopPropagation(); e.preventDefault(); }
  const url = `${window.location.origin}/?id=${softwareId}`;
  copyToClipboard(url).then(() => {
    showToast(`已复制 [${softwareName}] 的局域网页面分享链接！`, 'success');
  }).catch(() => {
    showToast(`页面地址: ${url}`, 'info');
  });
}

