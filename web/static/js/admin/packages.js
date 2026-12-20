// SoftWeb Admin Packages, Local Upload, Local Disk Scan & Health Check Module

async function jumpToSoftwarePackages(softwareId) {
  await populateSoftwareSelects();
  const filterSelect = document.getElementById('packageSoftwareFilter');
  const searchInput = document.getElementById('packageSoftwareSearch');
  if (filterSelect) {
    filterSelect.value = String(softwareId);
  }
  if (searchInput) {
    const matched = adminSoftwares.find(s => s.id === softwareId);
    searchInput.value = matched ? matched.name : '';
    toggleClearSearchBtn('packageSoftwareSearch', 'clearPackageSoftwareSearch');
  }
  switchTab('packages', null, true, true);
}

function findSubscriptionForSoftware(sw) {
  if (!sw) return null;
  if (sw.source_software_id && subscribedMap.has(sw.source_software_id)) {
    return subscribedMap.get(sw.source_software_id);
  }
  const lowerName = (sw.name || '').trim().toLowerCase();
  if (!lowerName) return null;
  for (const sub of subscribedMap.values()) {
    if ((sub.software_name || '').trim().toLowerCase() === lowerName) {
      return sub;
    }
  }
  return null;
}

function compareVersionsDescJS(a, b) {
  const parseParts = (v) => String(v || '').trim().replace(/^v/i, '').split(/[^a-zA-Z0-9]+/).filter(Boolean);
  const pa = parseParts(a);
  const pb = parseParts(b);
  const len = Math.max(pa.length, pb.length);
  for (let i = 0; i < len; i++) {
    const x = pa[i] || '0';
    const y = pb[i] || '0';
    const nx = /^\d+$/.test(x) ? parseInt(x, 10) : NaN;
    const ny = /^\d+$/.test(y) ? parseInt(y, 10) : NaN;
    if (!Number.isNaN(nx) && !Number.isNaN(ny)) {
      if (nx !== ny) return ny - nx;
    } else if (x !== y) {
      return y.localeCompare(x);
    }
  }
  return 0;
}

function buildPackageLifecycleRankMap(packages) {
  const grouped = new Map();
  packages.forEach(p => {
    if (p.file_status !== 1 || p.tag_type === 3) return;
    if (!grouped.has(p.software_id)) grouped.set(p.software_id, []);
    grouped.get(p.software_id).push(p);
  });
  const rankMap = new Map();
  grouped.forEach((list, swID) => {
    const sorted = [...list].sort((a, b) => compareVersionsDescJS(a.version, b.version) || (a.tag_type - b.tag_type) || (b.id - a.id));
    const verRank = new Map();
    let idx = 0;
    sorted.forEach(item => {
      const v = (item.version || '').trim();
      if (v && !verRank.has(v)) {
        verRank.set(v, idx++);
      }
    });
    rankMap.set(swID, verRank);
  });
  return rankMap;
}

function renderPackageRetentionBanner() {
  const banner = document.getElementById('packageRetentionBanner');
  if (!banner) return;
  const filterVal = parseInt(document.getElementById('packageSoftwareFilter')?.value || '0', 10);
  if (!filterVal || filterVal <= 0) {
    banner.style.display = 'none';
    banner.innerHTML = '';
    return;
  }

  const sw = adminSoftwares.find(s => s.id === filterVal);
  const distinctAll = new Set(adminPackages.map(p => (p.version || '').trim()).filter(Boolean));
  const distinctActive = new Set(adminPackages.filter(p => p.file_status === 1 && p.tag_type !== 3).map(p => (p.version || '').trim()).filter(Boolean));
  const globalKeep = adminRetentionConfig.keepVersionsDefault || 3;
  const displayLimit = adminRetentionConfig.displayVersionsLimit ?? 3;
  const sub = findSubscriptionForSoftware(sw);

  const keepQuota = (sub && sub.keep_versions > 0) ? sub.keep_versions : globalKeep;
  const quotaSource = (sub && sub.keep_versions > 0) ? '独立配额' : '全局默认';
  const mismatchNote = distinctActive.size !== distinctAll.size ? `（可用 ${distinctActive.size}）` : '';
  const displayText = displayLimit === 0 ? '前台展示<b>全部</b>版本' : `前台展示最新 <b>${displayLimit}</b> 版`;

  const adjustBtn = sub
    ? `<button type="button" class="btn btn-secondary btn-sm" data-edit-keep-sub="${escapeHtml(sub.software_id)}">🎚️ 调整保留数</button>`
    : '';

  banner.innerHTML = `
    <div class="flex items-center gap-2.5 flex-wrap">
      <span>📦 <b>${escapeHtml(sw ? sw.name : '软件#' + filterVal)}</b></span>
      <span>&bull;</span>
      <span>已保留 <b>${distinctAll.size} / ${keepQuota}</b> 个版本${mismatchNote} <span class="text-muted">(${quotaSource})</span></span>
      <span>&bull;</span>
      <span>${displayText}</span>
    </div>
    <div class="flex items-center gap-2">
      ${adjustBtn}
      <button type="button" class="btn btn-primary btn-sm" data-open-upload-sw="${Number(filterVal)}">📤 传新版</button>
    </div>
  `;
  banner.style.display = 'flex';
}

async function editSubscriptionKeepVersions(sourceSoftwareId) {
  const sub = subscribedMap.get(sourceSoftwareId);
  if (!sub) return;
  const raw = await showPrompt({
    title: `调整「${sub.software_name || sourceSoftwareId}」版本保留数`,
    placeholder: '输入 0 表示跟随系统全局默认，或输入 1~100 指定独立保留数',
    defaultValue: String(sub.keep_versions || 0),
    tip: `💡 当前系统全局默认保留数为 ${adminRetentionConfig.keepVersionsDefault || 3} 个版本；填 0 可恢复跟随全局。`,
    confirmText: '保存策略',
    icon: '🎚️'
  });
  if (raw === null || raw === undefined || raw.trim() === '') return;
  const val = parseInt(raw.trim(), 10);
  if (Number.isNaN(val) || val < 0 || val > 100) {
    showToast('请输入 0~100 之间的整数（0 表示跟随全局默认）', 'error');
    return;
  }
  try {
    await fetchAPI('/api/v1/admin/sync/subscribe', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        software_id: sourceSoftwareId,
        category_id: sub.category_id || 1,
        keep_versions: val
      })
    });
    showToast(val === 0 ? '已恢复为跟随系统全局保留数' : `已设置该软件独立保留 ${val} 个版本`, 'success');
    await loadSyncStatus();
    renderPackageRetentionBanner();
  } catch (err) {
    showToast('更新保留策略失败: ' + err.message, 'error');
  }
}

async function loadAdminPackages() {
  const reqSeq = ++packagesReqSeq;
  const swId = document.getElementById('packageSoftwareFilter').value;
  try {
    const res = await fetchAPI(`/api/v1/admin/package/list?software_id=${encodeURIComponent(swId)}`);
    if (reqSeq !== packagesReqSeq) return;
    adminPackages = res.data || [];
    renderAdminPackageTable();
  } catch (err) {
    if (reqSeq !== packagesReqSeq) return;
    showToast('加载版本包失败: ' + err.message, 'error');
  }
}

function toggleSelectAllPackages(masterCheckbox) {
  const checkboxes = document.querySelectorAll('.pkg-checkbox');
  checkboxes.forEach(cb => {
    cb.checked = masterCheckbox.checked;
  });
  updateSelectedPackageCount();
}

function updateSelectedPackageCount() {
  const checkboxes = document.querySelectorAll('.pkg-checkbox:checked');
  const count = checkboxes.length;
  const allCheckboxes = document.querySelectorAll('.pkg-checkbox');
  const masterCheckbox = document.getElementById('selectAllPackagesCheckbox');
  if (masterCheckbox) {
    masterCheckbox.checked = allCheckboxes.length > 0 && count === allCheckboxes.length;
  }

  const batchBtn = document.getElementById('batchDeletePackagesBtn');
  const countSpan = document.getElementById('selectedPkgCount');
  if (batchBtn && countSpan) {
    countSpan.innerText = count;
    batchBtn.style.display = count > 0 ? 'inline-flex' : 'none';
  }
}

async function batchDeleteSelectedPackages() {
  const checkboxes = Array.from(document.querySelectorAll('.pkg-checkbox:checked'));
  const ids = checkboxes.map(cb => cb.value);
  if (ids.length === 0) {
    showToast('请先勾选需要删除的版本包', 'warning');
    return;
  }

  const ok = await showConfirm({
    title: '批量删除版本包',
    message: `确定要批量删除选中的 ${ids.length} 个版本包吗？`,
    tip: '⚠️ 点击【确认删除】将同步清除服务器磁盘上的对应安装包物理文件，此操作不可逆。',
    confirmText: '确认删除',
    cancelText: '取消',
    type: 'danger'
  });
  if (!ok) return;

  const batchBtn = document.getElementById('batchDeletePackagesBtn');
  const oldBtnHTML = batchBtn ? batchBtn.innerHTML : '';
  if (batchBtn) {
    batchBtn.disabled = true;
    const spanEl = batchBtn.querySelector('span');
    if (spanEl) spanEl.textContent = '删除中...';
  }

  let successCount = 0;
  let failCount = 0;

  for (const id of ids) {
    try {
      await fetchAPI(`/api/v1/package?id=${id}&delete_file=true`, { method: 'DELETE' });
      successCount++;
    } catch (err) {
      failCount++;
      console.error(`Failed to delete package ${id}:`, err);
    }
  }

  if (batchBtn) {
    batchBtn.disabled = false;
    batchBtn.style.display = 'none';
    batchBtn.innerHTML = oldBtnHTML;
    const countEl = document.getElementById('selectedPkgCount');
    if (countEl) countEl.textContent = '0';
  }

  if (failCount === 0) {
    showToast(`成功批量删除 ${successCount} 个版本包`, 'success');
  } else {
    showToast(`批量删除完成: 成功 ${successCount} 个, 失败 ${failCount} 个`, 'warning');
  }

  const masterCheckbox = document.getElementById('selectAllPackagesCheckbox');
  if (masterCheckbox) masterCheckbox.checked = false;

  await loadAdminPackages();
  await loadAdminSoftwares();
  await loadStats();
}

function renderAdminPackageTable() {
  renderPackageRetentionBanner();
  const filterVal = parseInt(document.getElementById('packageSoftwareFilter')?.value || '0', 10);
  const showSoftwareCol = !(filterVal > 0);
  const softColHead = document.getElementById('pkgSoftColHead');
  if (softColHead) softColHead.style.display = showSoftwareCol ? '' : 'none';

  const tbody = document.getElementById('adminPackageTableBody');
  tbody.innerHTML = '';

  const masterCheckbox = document.getElementById('selectAllPackagesCheckbox');
  if (masterCheckbox) masterCheckbox.checked = false;
  const batchBtn = document.getElementById('batchDeletePackagesBtn');
  if (batchBtn) batchBtn.style.display = 'none';

  if (adminPackages.length === 0) {
    const colSpan = showSoftwareCol ? 7 : 6;
    tbody.innerHTML = `<tr><td colspan="${colSpan}" class="text-center py-6 text-muted">暂无版本包数据</td></tr>`;
    return;
  }

  const rankMap = buildPackageLifecycleRankMap(adminPackages);
  const displayLimit = adminRetentionConfig.displayVersionsLimit ?? 3;
  const searchKw = (filterVal > 0 ? '' : (document.getElementById('packageSoftwareSearch')?.value || '')).trim().toLowerCase();
  const visiblePackages = searchKw
    ? adminPackages.filter(p =>
        (p.software_name || '').toLowerCase().includes(searchKw) ||
        (p.version || '').toLowerCase().includes(searchKw) ||
        (p.os || '').toLowerCase().includes(searchKw))
    : adminPackages;

  if (visiblePackages.length === 0) {
    const colSpan = showSoftwareCol ? 7 : 6;
    tbody.innerHTML = `<tr><td colspan="${colSpan}" class="text-center py-6 text-muted">未找到匹配的版本包</td></tr>`;
    return;
  }

  visiblePackages.forEach(pkg => {
    const tr = document.createElement('tr');
    const pkgId = Number(pkg.id);
    const tagBadgeHtml = (pkg.tag_type && pkg.tag_type > 1) ? ` ${getTagBadge(pkg.tag_type)}` : '';

    let lifecycleBadgeHtml = '';
    if (pkg.tag_type === 3) {
      lifecycleBadgeHtml = ` <span class="badge badge-danger" style="font-size:0.68rem;">前台隐藏</span>`;
    } else if (pkg.file_status === 1) {
      const swRanks = rankMap.get(pkg.software_id);
      const rank = swRanks ? swRanks.get((pkg.version || '').trim()) : undefined;
      if (rank === 0) {
        lifecycleBadgeHtml = ` <span class="badge badge-success" style="font-size:0.68rem;">当前最新</span>`;
      } else if (rank !== undefined && (displayLimit === 0 || rank < displayLimit)) {
        lifecycleBadgeHtml = ` <span class="badge badge-info" style="font-size:0.68rem;">前台可见</span>`;
      } else if (rank !== undefined) {
        lifecycleBadgeHtml = ` <span class="badge badge-gray" style="font-size:0.68rem;" title="已保留在后台历史库中，超出前台展示数量上限">历史归档</span>`;
      }
    }

    const softCellHtml = showSoftwareCol
      ? `<td><b class="text-truncate" style="max-width: 160px; display: inline-block;" title="${escapeHtml(pkg.software_name || '')}">${escapeHtml(pkg.software_name || '软件#' + pkg.software_id)}</b></td>`
      : '';

    tr.innerHTML = `
      <td style="text-align: center;"><input type="checkbox" class="pkg-checkbox" value="${pkgId}"></td>
      ${softCellHtml}
      <td><div class="flex items-center gap-1.5 flex-wrap"><b class="text-primary font-mono">${escapeHtml(pkg.version)}</b>${tagBadgeHtml}${lifecycleBadgeHtml}</div></td>
      <td style="text-align: center;"><span class="badge badge-gray font-mono text-xs" style="white-space: nowrap;">${escapeHtml(pkg.os)} / ${escapeHtml(pkg.arch)}</span></td>
      <td style="text-align: center; font-weight: 500; white-space: nowrap;">${escapeHtml(pkg.size)}</td>
      <td style="text-align: center; white-space: nowrap;">${getFileStatusBadge(pkg.file_status)}</td>
      <td style="text-align: right; white-space: nowrap;">
        <div class="flex items-center justify-end gap-1.5">
          <button type="button" class="btn btn-secondary btn-sm" style="padding: 0 0.58rem;" data-action="edit-pkg" data-id="${pkgId}" title="编辑版本信息 / 切换废弃隐藏 / 查看 SHA256">${appleIcon('edit', 12)}<span>编辑</span></button>
          <a href="/api/v1/package/local-download?package_id=${pkgId}" class="btn btn-tinted btn-sm" style="padding: 0 0.5rem;" title="下载安装包">${appleIcon('download', 12)}</a>
          <button type="button" class="btn btn-secondary btn-sm" style="padding: 0 0.5rem;" data-action="check-pkg" data-id="${pkgId}" title="单文件完整性检测">${appleIcon('search', 12)}</button>
          <button type="button" class="btn btn-danger-tinted btn-sm" style="padding: 0 0.5rem;" data-action="delete-pkg" data-id="${pkgId}" title="删除此版本包">${appleIcon('trash', 12)}</button>
        </div>
      </td>
    `;
    tbody.appendChild(tr);
  });
}

function openEditPackageModal(pkgId) {
  const pkg = adminPackages.find(p => p.id === pkgId);
  if (!pkg) return;
  document.getElementById('editPkgId').value = pkg.id;
  document.getElementById('editPackageModalTitle').innerText = `编辑版本包 · ${pkg.software_name || '软件#' + pkg.software_id}`;
  document.getElementById('editPkgVersion').value = pkg.version || '';
  document.getElementById('editPkgTagType').value = String(pkg.tag_type || 1);
  const shaEl = document.getElementById('editPkgSha');
  if (shaEl) shaEl.value = pkg.sha256 || '-';

  const osSel = document.getElementById('editPkgOS');
  const matchedOS = ['Windows', 'macOS', 'Linux', 'All'].find(o => o.toLowerCase() === (pkg.os || '').toLowerCase()) || 'Windows';
  if (osSel) osSel.value = matchedOS;
  updateArchOptionsForOS(matchedOS, pkg.arch || 'x64', 'editPkgArch');

  document.getElementById('editPkgPublishTime').value = (pkg.publish_time || '').substring(0, 10);
  document.getElementById('editPkgChangelog').value = pkg.changelog || '';
  document.getElementById('editPackageModal').style.display = 'flex';
}

async function submitEditPackage(e) {
  e.preventDefault();
  const id = parseInt(document.getElementById('editPkgId').value, 10);
  const payload = {
    id: id,
    version: document.getElementById('editPkgVersion').value.trim(),
    os: document.getElementById('editPkgOS').value,
    arch: document.getElementById('editPkgArch').value,
    tag_type: parseInt(document.getElementById('editPkgTagType').value, 10) || 1,
    publish_time: document.getElementById('editPkgPublishTime').value,
    changelog: document.getElementById('editPkgChangelog').value
  };
  if (!id || !payload.version) {
    showToast('版本号不能为空', 'warning');
    return;
  }
  try {
    await fetchAPI('/api/v1/package', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });
    showToast('版本包信息已更新', 'success');
    closeModal('editPackageModal');
    await loadAdminPackages();
    await loadAdminSoftwares();
  } catch (err) {
    showToast('更新失败: ' + err.message, 'error');
  }
}

// --- OS & CPU Architecture Cascading Linkage ---
const OS_ARCH_MAP = {
  'Windows': [
    { value: 'x64', label: 'x64 (64位 / 推荐)' },
    { value: 'x86', label: 'x86 (32位 传统兼容)' },
    { value: 'arm64', label: 'arm64 (Windows on ARM / 骁龙)' },
    { value: 'all', label: 'all (通用 / 绿色免安装)' }
  ],
  'macOS': [
    { value: 'Universal', label: 'Universal (通用架构 / Intel & M系列双架构)' },
    { value: 'arm64', label: 'arm64 (Apple Silicon M1~M4系列专用)' },
    { value: 'x64', label: 'x64 (Intel 64位 CPU专用)' }
  ],
  'Linux': [
    { value: 'x64', label: 'x64 (amd64 / 64位主流)' },
    { value: 'arm64', label: 'arm64 (aarch64 / 国产信创飞腾/鲲鹏)' },
    { value: 'loongarch64', label: 'loongarch64 (龙芯信创)' },
    { value: 'x86', label: 'x86 (32位 i386)' },
    { value: 'all', label: 'all (通用脚本 / noarch)' }
  ],
  'All': [
    { value: 'all', label: 'all (跨平台通用免编译)' },
    { value: 'x64', label: 'x64 (64位)' },
    { value: 'arm64', label: 'arm64 (64位)' }
  ]
};

function updateArchOptionsForOS(os, selectedArch = null, targetSelectId = 'pkgFormArch') {
  const archSelect = document.getElementById(targetSelectId);
  if (!archSelect) return;

  const list = OS_ARCH_MAP[os] || OS_ARCH_MAP['Windows'];
  const currentVal = selectedArch || archSelect.value;

  archSelect.innerHTML = '';
  let matchFound = false;

  list.forEach(item => {
    const opt = document.createElement('option');
    opt.value = item.value;
    opt.textContent = item.label;
    if (currentVal && (item.value.toLowerCase() === currentVal.toLowerCase())) {
      opt.selected = true;
      matchFound = true;
    }
    archSelect.appendChild(opt);
  });

  if (!matchFound && list.length > 0) {
    archSelect.value = list[0].value;
  }
}

function getArchOptionsHTMLForOS(os, selectedArch = '') {
  const list = OS_ARCH_MAP[os] || OS_ARCH_MAP['Windows'];
  return list.map(item => {
    const isSelected = selectedArch && (item.value.toLowerCase() === selectedArch.toLowerCase());
    return `<option value="${item.value}" ${isSelected ? 'selected' : ''}>${item.value}</option>`;
  }).join('');
}

function updateScanItemArch(osSelect) {
  const tr = osSelect.closest('tr');
  if (!tr) return;
  const archSelect = tr.querySelector('.scan-item-arch');
  if (!archSelect) return;
  archSelect.innerHTML = getArchOptionsHTMLForOS(osSelect.value);
}

function extractVersionFromFilename(filename) {
  const base = filename.substring(0, filename.lastIndexOf('.')) || filename;
  const m = base.match(/(?:[_\-vV]|\b)(\d+\.\d+(?:\.\d+)*(?:[-_](?:beta|rc|alpha|preview)\d*)?)/i);
  if (m && m[1]) return m[1];
  const m2 = base.match(/(\d+\.\d+)/);
  if (m2 && m2[1]) return m2[1];
  return '';
}

let uploadPackageMode = 'existing';

function handleFileSelectionForPackage(input) {
  if (!input.files || !input.files[0]) return;
  const file = input.files[0];
  const filename = file.name;
  const lower = filename.toLowerCase();

  let detectedOS = null;
  if (lower.endsWith('.dmg') || lower.endsWith('.pkg')) {
    detectedOS = 'macOS';
  } else if (lower.endsWith('.exe') || lower.endsWith('.msi')) {
    detectedOS = 'Windows';
  } else if (lower.endsWith('.deb') || lower.endsWith('.rpm') || lower.endsWith('.appimage') || lower.endsWith('.apk')) {
    detectedOS = 'Linux';
  } else if (lower.includes('mac') || lower.includes('darwin') || lower.includes('osx')) {
    detectedOS = 'macOS';
  } else if (lower.includes('win') || lower.includes('setup') || lower.includes('install')) {
    detectedOS = 'Windows';
  } else if (lower.includes('linux') || lower.includes('ubuntu') || lower.includes('debian') || lower.includes('centos') || lower.includes('fedora')) {
    detectedOS = 'Linux';
  }

  let detectedArch = null;
  if (lower.includes('universal')) {
    detectedArch = 'Universal';
  } else if (lower.includes('loongarch64') || lower.includes('loongarch') || lower.includes('la64')) {
    detectedArch = 'loongarch64';
  } else if (lower.includes('arm64') || lower.includes('aarch64') || lower.includes('_arm.') || lower.includes('-arm.')) {
    detectedArch = 'arm64';
  } else if (detectedOS === 'macOS' && (lower.includes('m1') || lower.includes('m2') || lower.includes('m3') || lower.includes('m4') || lower.includes('apple'))) {
    detectedArch = 'arm64';
  } else if (lower.includes('x86_64') || lower.includes('amd64') || lower.includes('x64') || lower.includes('64bit') || lower.includes('win64')) {
    detectedArch = 'x64';
  } else if (lower.includes('i386') || lower.includes('i686') || lower.includes('x86') || lower.includes('32bit') || lower.includes('win32')) {
    detectedArch = 'x86';
  }

  const versionInput = document.getElementById('pkgFormVersion');
  const detectedVer = extractVersionFromFilename(filename);
  if (versionInput && (!versionInput.value || versionInput.value.trim() === '') && detectedVer) {
    versionInput.value = detectedVer;
  }

  if (uploadPackageMode === 'new') {
    const newNameInput = document.getElementById('pkgNewSoftwareName');
    if (newNameInput && !newNameInput.value.trim()) {
      const base = filename.substring(0, filename.lastIndexOf('.')) || filename;
      let cleaned = base.replace(/[-_\s.]*[vV]?\d+\.\d+(?:\.\d+)*.*$/, '');
      cleaned = cleaned.replace(/[-_\s.]*(?:win(?:32|64)?|mac(?:os)?|darwin|linux|x86_64|amd64|x64|x86|arm64|aarch64|universal|setup|installer)+$/ig, '');
      cleaned = cleaned.replace(/[._-]+/g, ' ').trim();
      if (cleaned) newNameInput.value = cleaned;
    }
  }

  if (detectedOS) {
    const osSelect = document.getElementById('pkgFormOS');
    if (osSelect) {
      osSelect.value = detectedOS;
      updateArchOptionsForOS(detectedOS, detectedArch);
    }
    showToast(`已智能识别：系统「${detectedOS}」${detectedArch ? `，架构「${detectedArch}」` : ''}${detectedVer ? `，版本「${detectedVer}」` : ''}`, 'info');
  } else if (detectedArch) {
    const osSelect = document.getElementById('pkgFormOS');
    const currentOS = osSelect ? osSelect.value : 'Windows';
    updateArchOptionsForOS(currentOS, detectedArch);
  }
}

function setUploadPackageMode(mode) {
  uploadPackageMode = (mode === 'new') ? 'new' : 'existing';
  const existingBtn = document.getElementById('pkgModeExistingBtn');
  const newBtn = document.getElementById('pkgModeNewBtn');
  const existingWrap = document.getElementById('pkgExistingSoftwareWrap');
  const newWrap = document.getElementById('pkgNewSoftwareWrap');
  const existingSel = document.getElementById('pkgFormSoftware');
  const newNameInp = document.getElementById('pkgNewSoftwareName');

  if (uploadPackageMode === 'new') {
    if (existingBtn) existingBtn.className = 'btn btn-secondary btn-sm flex-1';
    if (newBtn) newBtn.className = 'btn btn-primary btn-sm flex-1';
    if (existingWrap) existingWrap.style.display = 'none';
    if (newWrap) newWrap.style.display = 'flex';
    if (existingSel) existingSel.required = false;
    if (newNameInp) newNameInp.required = true;
    populateCategorySelects(null, 'pkgNewSoftwareCategory');
  } else {
    if (existingBtn) existingBtn.className = 'btn btn-primary btn-sm flex-1';
    if (newBtn) newBtn.className = 'btn btn-secondary btn-sm flex-1';
    if (existingWrap) existingWrap.style.display = 'block';
    if (newWrap) newWrap.style.display = 'none';
    if (existingSel) existingSel.required = true;
    if (newNameInp) newNameInp.required = false;
  }
}

function openUploadPackageModal(presetSoftwareId = null) {
  document.getElementById('pkgUploadForm').reset();
  populateSoftwareSelects(presetSoftwareId);
  populateCategorySelects(null, 'pkgNewSoftwareCategory');

  document.getElementById('pkgFormPublishTime').value = new Date().toISOString().substring(0, 10);
  document.getElementById('uploadProgressContainer').style.display = 'none';
  document.getElementById('uploadProgressBar').style.width = '0%';
  document.getElementById('uploadPercent').innerText = '0%';
  document.getElementById('submitPkgBtn').disabled = false;

  const titleEl = document.getElementById('uploadPackageModalTitle');
  if (presetSoftwareId) {
    setUploadPackageMode('existing');
    const sw = adminSoftwares.find(s => s.id === presetSoftwareId);
    if (titleEl) titleEl.innerText = sw ? `为「${sw.name}」上传新版本` : '上传新版本安装包';
  } else {
    if (titleEl) titleEl.innerText = '本地上传软件包';
    setUploadPackageMode(adminSoftwares.length === 0 ? 'new' : 'existing');
  }

  const osSelect = document.getElementById('pkgFormOS');
  const initialOS = osSelect ? osSelect.value || 'Windows' : 'Windows';
  updateArchOptionsForOS(initialOS);

  document.getElementById('uploadPackageModal').style.display = 'flex';
}

async function handlePackageUpload(e) {
  e.preventDefault();
  const fileInput = document.getElementById('pkgFormFile');
  if (!fileInput.files || !fileInput.files[0]) {
    showToast('请选择要上传的文件', 'warning');
    return;
  }

  const file = fileInput.files[0];
  const formData = new FormData();

  if (uploadPackageMode === 'new') {
    const swName = (document.getElementById('pkgNewSoftwareName')?.value || '').trim();
    if (!swName) {
      showToast('请填写新软件名称', 'warning');
      document.getElementById('pkgNewSoftwareName')?.focus();
      return;
    }
    formData.append('software_id', '0');
    formData.append('software_name', swName);
    formData.append('category_id', document.getElementById('pkgNewSoftwareCategory')?.value || '0');
    formData.append('software_icon', (document.getElementById('pkgNewSoftwareIcon')?.value || '').trim());
    formData.append('software_desc', (document.getElementById('pkgNewSoftwareDesc')?.value || '').trim());
  } else {
    const swId = document.getElementById('pkgFormSoftware').value;
    if (!swId) {
      showToast('请选择要关联的已有软件，或切换为「新建软件并上传」', 'warning');
      return;
    }
    formData.append('software_id', swId);
  }

  formData.append('file', file);
  formData.append('version', document.getElementById('pkgFormVersion').value.trim());
  formData.append('os', document.getElementById('pkgFormOS').value);
  formData.append('arch', document.getElementById('pkgFormArch').value);
  formData.append('tag_type', document.getElementById('pkgFormTagType').value);
  formData.append('publish_time', document.getElementById('pkgFormPublishTime').value);
  formData.append('changelog', document.getElementById('pkgFormChangelog').value);

  const progressContainer = document.getElementById('uploadProgressContainer');
  const progressBar = document.getElementById('uploadProgressBar');
  const progressPercent = document.getElementById('uploadPercent');
  const submitBtn = document.getElementById('submitPkgBtn');

  progressContainer.style.display = 'block';
  submitBtn.disabled = true;

  if (activeUploadXHR) {
    try { activeUploadXHR.abort(); } catch (_) {}
  }
  const xhr = new XMLHttpRequest();
  activeUploadXHR = xhr;
  xhr.open('POST', '/api/v1/package/upload', true);
  xhr.withCredentials = true;

  xhr.upload.onprogress = (ev) => {
    if (ev.lengthComputable) {
      const percent = Math.round((ev.loaded / ev.total) * 100);
      progressBar.style.width = percent + '%';
      progressPercent.innerText = percent + '%';
    }
  };

  xhr.onload = async () => {
    if (activeUploadXHR === xhr) activeUploadXHR = null;
    submitBtn.disabled = false;
    if (xhr.status === 401) {
      cleanupAdminSessionState();
      showToast('登录已过期，请重新登录', 'warning');
      window.location.href = '/login.html';
      return;
    }
    try {
      const res = JSON.parse(xhr.responseText);
      if (xhr.status >= 200 && xhr.status < 300 && res.code === 200) {
        showToast('软件包上传并入库成功！', 'success');
        closeModal('uploadPackageModal');
        document.getElementById('pkgUploadForm').reset();
        await loadAdminPackages();
        await loadAdminSoftwares();
        await loadStats();
      } else {
        showToast(res.msg || '上传失败', 'error');
      }
    } catch (err) {
      showToast('响应解析失败: ' + err.message, 'error');
    }
  };

  xhr.onerror = () => {
    if (activeUploadXHR === xhr) activeUploadXHR = null;
    submitBtn.disabled = false;
    showToast('网络请求错误，上传失败', 'error');
  };

  xhr.onabort = () => {
    if (activeUploadXHR === xhr) activeUploadXHR = null;
    submitBtn.disabled = false;
  };

  xhr.send(formData);
}

async function checkSinglePackageFile(id) {
  try {
    const res = await fetchAPI(`/api/v1/package/check-file?id=${encodeURIComponent(id)}`, { method: 'POST' });
    showToast(`检测完成: ${res.data.status_text}`, res.data.file_status === 1 ? 'success' : 'warning');
    await loadAdminPackages();
  } catch (err) {
    showToast(err.message, 'error');
  }
}

async function deletePackage(id) {
  const ok = await showConfirm({
    title: '删除版本包',
    message: '确定要删除该版本包吗？',
    tip: '⚠️ 点击【确认删除】将同步清除服务器磁盘上的对应安装包物理文件，此操作不可逆。',
    confirmText: '确认删除',
    cancelText: '取消',
    type: 'danger'
  });
  if (!ok) return;

  try {
    await fetchAPI(`/api/v1/package?id=${id}&delete_file=true`, { method: 'DELETE' });
    showToast('版本包删除成功', 'success');
    await loadAdminPackages();
    await loadAdminSoftwares();
    await loadStats();
  } catch (err) {
    showToast(err.message, 'error');
  }
}
