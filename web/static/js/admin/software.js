// SoftWeb Admin Software Management Module

async function loadAdminSoftwares() {
  try {
    const res = await fetchAPI('/api/v1/admin/software/list');
    adminSoftwares = res.data || [];
    renderAdminSoftwareTable();
    populateSoftwareSelects();
  } catch (err) {
    showToast('加载软件失败: ' + err.message, 'error');
  }
}

function renderAdminPlatformBadges(platforms) {
  const list = Array.isArray(platforms) ? platforms : [];
  if (list.length === 0) {
    return `<span class="badge badge-gray" style="font-size: 0.66rem; padding: 0.1rem 0.38rem;">待传包</span>`;
  }
  return list.map(p => {
    let style = 'background: rgba(16, 185, 129, 0.12); color: #059669;';
    if (p === 'Windows') style = 'background: rgba(0, 122, 255, 0.12); color: #0071e3;';
    else if (p === 'macOS') style = 'background: rgba(168, 85, 247, 0.14); color: #9333ea;';
    else if (p === 'Linux') style = 'background: rgba(245, 158, 11, 0.15); color: #d97706;';
    const label = p === 'All' ? '通用' : p;
    return `<span class="badge" style="${style} font-size: 0.66rem; padding: 0.1rem 0.38rem; font-weight: 600;">${escapeHtml(label)}</span>`;
  }).join('');
}

function renderAdminSoftwareTable() {
  const tbody = document.getElementById('adminSoftwareTableBody');
  const search = (document.getElementById('adminSoftwareSearch').value || '').trim().toLowerCase();
  const platFilter = (document.getElementById('adminSoftwarePlatformFilter')?.value || 'all');
  tbody.innerHTML = '';

  const filtered = adminSoftwares.filter(s => {
    const matchSearch = !search || s.name.toLowerCase().includes(search) || (s.remark && s.remark.toLowerCase().includes(search));
    if (!matchSearch) return false;
    if (platFilter === 'all') return true;
    const plats = Array.isArray(s.platforms) ? s.platforms : [];
    if (platFilter === 'All') return plats.length === 0 || plats.includes('All');
    return plats.includes(platFilter);
  });

  filtered.forEach(sw => {
    const tr = document.createElement('tr');
    const safeIconSrc = sanitizeUrl(sw.icon || '', true);
    const initials = (sw.name || 'SW').substring(0, 2);
    const fallbackBadge = `<div style="width: 2.25rem; height: 2.25rem; border-radius: 0.58rem; border: 1px solid var(--apple-hairline); background: var(--apple-surface); display: flex; align-items: center; justify-content: center; font-size: 0.72rem; font-weight: 700; color: var(--apple-text-secondary);">${escapeHtml(initials)}</div>`;
    const iconTag = safeIconSrc ?
      `<img src="${escapeHtml(safeIconSrc)}" alt="${escapeHtml(sw.name)}" style="width: 2.25rem; height: 2.25rem; border-radius: 0.58rem; border: 1px solid var(--apple-hairline); background: var(--apple-surface); padding: 0.15rem; object-fit: contain;" data-fallback-initials="${escapeHtml(initials)}" data-fallback-width="2.25rem" data-fallback-height="2.25rem" data-fallback-radius="0.58rem" data-fallback-border="1px solid var(--apple-hairline)" data-fallback-bg="var(--apple-surface)" data-fallback-color="var(--apple-text-secondary)" data-fallback-font="0.72rem">` :
      fallbackBadge;

    const ut = (sw.update_time && !sw.update_time.startsWith('0001')) ? sw.update_time.substring(0, 10) : '-';
    const verCount = sw.total_versions_count || 0;
    const swId = Number(sw.id);
    const verCellHtml = verCount > 0
      ? `<div class="flex items-center gap-1.5 flex-wrap"><span class="badge badge-primary">${escapeHtml(sw.latest_ver || '-')}</span><button type="button" class="badge badge-info" style="cursor: pointer; border: none;" data-action="jump-sw-packages" data-id="${swId}" title="查看并管理该软件保留的 ${verCount} 个版本">${verCount} 版</button></div>`
      : `<span class="badge badge-primary">${escapeHtml(sw.latest_ver || '-')}</span>`;

    const platTagsHtml = renderAdminPlatformBadges(sw.platforms);
    const srcTagHtml = formatAdminSourceTag(sw.source);

    tr.innerHTML = `
      <td>${swId}</td>
      <td>${iconTag}</td>
      <td>
        <div class="font-bold">${escapeHtml(sw.name)}</div>
        <div class="flex items-center gap-1 flex-wrap mt-1">${platTagsHtml}${srcTagHtml}</div>
      </td>
      <td><span class="badge badge-gray">${escapeHtml(sw.category_name || '-')}</span></td>
      <td>${verCellHtml}</td>
      <td>${sw.download_count}</td>
      <td>${sw.status === 1 ? '<span class="badge badge-success">正常展示</span>' : '<span class="badge badge-danger">已隐藏</span>'}</td>
      <td class="text-xs text-muted">${ut}</td>
      <td style="text-align: right; white-space: nowrap;">
        <div class="flex items-center justify-end gap-1.5">
          <button type="button" class="btn btn-secondary btn-sm" data-action="jump-sw-packages" data-id="${swId}" title="查看并管理该软件的所有历史版本安装包">${appleIcon('package', 12)}<span>版本 (${verCount})</span></button>
          <button type="button" class="btn btn-tinted btn-sm" data-action="open-upload-pkg" data-id="${swId}" title="为该软件上传新版本安装包">${appleIcon('upload', 12)}<span>传新版</span></button>
          <button type="button" class="btn btn-secondary btn-sm" data-action="open-merge-sw" data-id="${swId}" title="将该软件合并到另一同平台主软件中">${appleIcon('link', 12)}<span>合并</span></button>
          <button type="button" class="btn btn-secondary btn-sm" data-action="edit-sw" data-id="${swId}">编辑</button>
          <button type="button" class="btn btn-danger-tinted btn-sm" data-action="delete-sw" data-id="${swId}">删除</button>
        </div>
      </td>
    `;
    hydrateFallbackImages(tr);
    tbody.appendChild(tr);
  });
}

function populateSoftwareSelects(selectedId = null) {
  const filterInput = document.getElementById('packageSoftwareFilter');
  const searchInput = document.getElementById('packageSoftwareSearch');
  const formSelect = document.getElementById('pkgFormSoftware');

  const currentFilterVal = parseInt(filterInput ? filterInput.value : '0', 10) || 0;
  let currentFormVal = formSelect ? formSelect.value : '';
  if (selectedId) currentFormVal = String(selectedId);

  if (formSelect) {
    formSelect.innerHTML = '<option value="">请选择软件</option>';
  }

  adminSoftwares.forEach(sw => {
    if (formSelect) formSelect.innerHTML += `<option value="${sw.id}">${escapeHtml(sw.name)}</option>`;
  });

  if (currentFilterVal > 0 && searchInput) {
    const matched = adminSoftwares.find(s => s.id === currentFilterVal);
    if (matched) {
      searchInput.value = matched.name;
      toggleClearSearchBtn('packageSoftwareSearch', 'clearPackageSoftwareSearch');
    }
  }
  if (formSelect && currentFormVal) formSelect.value = currentFormVal;
}

function selectPackageFilterSoftware(softwareId) {
  const idNum = parseInt(softwareId, 10) || 0;
  const filterInput = document.getElementById('packageSoftwareFilter');
  const searchInput = document.getElementById('packageSoftwareSearch');
  const dropdown = document.getElementById('packageSoftwareDropdown');
  const matched = idNum > 0 ? adminSoftwares.find(s => s.id === idNum) : null;
  if (filterInput) filterInput.value = String(idNum);
  if (searchInput) searchInput.value = matched ? matched.name : '';
  toggleClearSearchBtn('packageSoftwareSearch', 'clearPackageSoftwareSearch');
  if (dropdown) dropdown.style.display = 'none';
  loadAdminPackages();
}

function clearPackageSoftwareFilter() {
  selectPackageFilterSoftware(0);
  document.getElementById('packageSoftwareSearch')?.focus();
}

function showPackageSoftwareSuggestions() {
  const dropdown = document.getElementById('packageSoftwareDropdown');
  if (!dropdown) return;
  const filterVal = parseInt(document.getElementById('packageSoftwareFilter')?.value || '0', 10) || 0;
  const keyword = (document.getElementById('packageSoftwareSearch')?.value || '').trim().toLowerCase();
  const lockedName = filterVal > 0 ? (adminSoftwares.find(s => s.id === filterVal)?.name || '').toLowerCase() : '';
  const q = (filterVal > 0 && keyword === lockedName) ? '' : keyword;

  const matches = adminSoftwares.filter(sw => !q || (sw.name || '').toLowerCase().includes(q)).slice(0, 12);
  if (matches.length === 0 && !filterVal) {
    dropdown.style.display = 'none';
    return;
  }

  let html = `<button type="button" class="apple-suggest-item ${filterVal === 0 ? 'active' : ''}" data-action="select-pkg-filter-sw" data-id="0"><span>全部软件的版本包</span><span class="text-xs text-muted font-mono">${adminSoftwares.length} 款</span></button>`;
  matches.forEach(sw => {
    const verCnt = sw.total_versions_count || 0;
    const safeName = escapeHtml(sw.name || '');
    html += `<button type="button" class="apple-suggest-item ${filterVal === sw.id ? 'active' : ''}" data-action="select-pkg-filter-sw" data-id="${Number(sw.id)}"><span class="truncate">${safeName}</span><span class="text-xs text-muted font-mono">${verCnt} 版</span></button>`;
  });
  dropdown.innerHTML = html;
  dropdown.style.display = 'block';
}

async function onPackageSoftwareSearchInput() {
  toggleClearSearchBtn('packageSoftwareSearch', 'clearPackageSoftwareSearch');
  const filterInput = document.getElementById('packageSoftwareFilter');
  const currentVal = parseInt(filterInput?.value || '0', 10) || 0;
  const kw = (document.getElementById('packageSoftwareSearch')?.value || '').trim();
  if (currentVal > 0) {
    const matched = adminSoftwares.find(s => s.id === currentVal);
    if (!matched || matched.name !== kw) {
      filterInput.value = '0';
      await loadAdminPackages();
    }
  }
  renderAdminPackageTable();
  showPackageSoftwareSuggestions();
}

function populateCategorySelects(selectedId = null, targetSelectId = null) {
  const targets = targetSelectId ? [targetSelectId] : ['swFormCategory', 'pkgNewSoftwareCategory'];
  targets.forEach(domId => {
    const catSelect = document.getElementById(domId);
    if (!catSelect) return;
    const currentVal = selectedId ? String(selectedId) : catSelect.value;
    catSelect.innerHTML = '';
    adminCategories.forEach(c => {
      catSelect.innerHTML += `<option value="${c.id}" ${String(c.id) === currentVal ? 'selected' : ''}>${escapeHtml(c.name)}</option>`;
    });
    if (currentVal && Array.from(catSelect.options).some(o => o.value === currentVal)) {
      catSelect.value = currentVal;
    }
  });
}

function openSoftwareModal(sw = null) {
  document.getElementById('softwareModalTitle').innerText = sw ? '编辑软件' : '新建软件';
  document.getElementById('swFormId').value = sw ? sw.id : '';
  document.getElementById('swFormName').value = sw ? sw.name : '';
  document.getElementById('swFormIcon').value = sw ? sw.icon : '';
  document.getElementById('swFormDesc').value = sw ? sw.desc : '';
  document.getElementById('swFormLatestVer').value = sw ? sw.latest_ver : '';
  document.getElementById('swFormRemark').value = sw ? sw.remark : '';
  document.getElementById('swFormStatus').value = sw ? sw.status : 1;

  populateCategorySelects(sw ? sw.category_id : null);
  document.getElementById('softwareModal').style.display = 'flex';
}

async function quickCreateCategoryInline(targetSelectId = 'swFormCategory') {
  const catName = await showPrompt({
    title: '新建软件分类',
    placeholder: '如：办公软件、数据库工具、设计作图...',
    tip: '💡 新建的分类将立即在当前所属分类中生效并自动高亮选中。',
    confirmText: '创建并选中',
    icon: '📁'
  });
  if (!catName || !catName.trim()) return;

  try {
    const res = await fetchAPI('/api/v1/category', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: catName.trim(), sort: 0, status: 1 })
    });
    showToast(`分类「${catName.trim()}」创建成功！`, 'success');
    await loadAdminCategories();

    const newCatId = res && res.data && res.data.id ? res.data.id : null;
    populateCategorySelects(newCatId);
    const targetEl = document.getElementById(targetSelectId);
    if (targetEl && newCatId) targetEl.value = String(newCatId);
  } catch (err) {
    showToast('创建分类失败: ' + err.message, 'error');
  }
}

function editSoftware(id) {
  const sw = adminSoftwares.find(s => s.id === id);
  if (sw) openSoftwareModal(sw);
}

function openMergeSoftwareModal(sourceId) {
  const src = adminSoftwares.find(s => s.id === sourceId);
  if (!src) return;
  const others = adminSoftwares.filter(s => s.id !== sourceId);
  if (others.length === 0) {
    showToast('暂无可并入的其他目标软件', 'warning');
    return;
  }

  document.getElementById('mergeSourceId').value = String(src.id);
  const srcPlats = (Array.isArray(src.platforms) && src.platforms.length > 0) ? src.platforms.join('/') : '待传包';
  document.getElementById('mergeSourceSummary').innerText = `#${src.id} ${src.name} [${srcPlats}] · ${src.total_versions_count || 0} 个版本 · ${src.download_count || 0} 次下载`;

  const srcPlatSet = new Set(Array.isArray(src.platforms) ? src.platforms : []);
  const hasSamePlatform = (item) => {
    const plats = Array.isArray(item.platforms) ? item.platforms : [];
    if (srcPlatSet.size === 0 || plats.length === 0) return true;
    return plats.some(p => srcPlatSet.has(p));
  };

  const sortedTargets = [...others].sort((a, b) => {
    const aSame = hasSamePlatform(a) ? 0 : 1;
    const bSame = hasSamePlatform(b) ? 0 : 1;
    if (aSame !== bSame) return aSame - bSame;
    return a.id - b.id;
  });

  const select = document.getElementById('mergeTargetSelect');
  select.innerHTML = sortedTargets.map(item => {
    const plats = (Array.isArray(item.platforms) && item.platforms.length > 0) ? item.platforms.join('/') : '待传包';
    const tag = hasSamePlatform(item) ? '[同平台推荐]' : '[跨平台 ⚠️]';
    return `<option value="${item.id}" data-same-plat="${hasSamePlatform(item) ? '1' : '0'}">${escapeHtml(`${tag} #${item.id} ${item.name} (${plats} · ${item.latest_ver || '-'})`)}</option>`;
  }).join('');

  updateMergeTargetWarning();
  document.getElementById('mergeSoftwareModal').style.display = 'flex';
}

function updateMergeTargetWarning() {
  const select = document.getElementById('mergeTargetSelect');
  const warn = document.getElementById('mergeTargetWarning');
  if (!select || !warn) return;
  const opt = select.options[select.selectedIndex];
  if (opt && opt.dataset.samePlat === '0') {
    warn.innerText = '⚠️ 所选目标软件与源软件操作系统不一致！常规场景建议保持 Windows 与 macOS 分端独立展示。';
    warn.style.display = 'block';
  } else {
    warn.style.display = 'none';
  }
}

async function submitMergeSoftware(e) {
  e.preventDefault();
  const sourceId = parseInt(document.getElementById('mergeSourceId').value, 10);
  const targetId = parseInt(document.getElementById('mergeTargetSelect').value, 10);
  if (!sourceId || !targetId || sourceId === targetId) return;

  const btn = document.getElementById('mergeSubmitBtn');
  const oldText = btn ? btn.innerText : '';
  if (btn) {
    btn.disabled = true;
    btn.innerText = '合并中...';
  }
  try {
    const res = await fetchAPI('/api/v1/admin/software/merge', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ source_id: sourceId, target_id: targetId })
    });
    showToast(res.msg || '软件合并成功', 'success');
    closeModal('mergeSoftwareModal');
    await Promise.all([loadAdminSoftwares(), loadStats()]);
    if (currentActiveTab === 'packages') loadAdminPackages();
  } catch (err) {
    showToast('合并失败: ' + err.message, 'error');
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.innerText = oldText || '确认合并';
    }
  }
}

async function uploadSoftwareIcon(input, targetInputId = 'swFormIcon') {
  if (!input.files || !input.files[0]) return;
  const formData = new FormData();
  formData.append('icon', input.files[0]);

  try {
    const res = await fetchAPI('/api/v1/admin/software/upload-icon', {
      method: 'POST',
      body: formData
    });
    const targetInput = document.getElementById(targetInputId);
    if (targetInput) targetInput.value = res.data.url;
    showToast('图标上传成功', 'success');
  } catch (err) {
    showToast('图标上传失败: ' + err.message, 'error');
  } finally {
    input.value = '';
  }
}

async function refreshMissingIcons() {
  const btn = document.getElementById('refreshIconsBtn');
  const labelEl = btn ? btn.querySelector('span') : null;
  const oldLabel = labelEl ? labelEl.textContent : '';
  if (btn) {
    btn.disabled = true;
    if (labelEl) labelEl.textContent = '补全中...';
  }
  try {
    const res = await fetchAPI('/api/v1/admin/software/refresh-icons', { method: 'POST' });
    showToast(res.msg || '图标补全执行完毕', 'success');
    await loadAdminSoftwares();
  } catch (err) {
    showToast('图标补全失败: ' + err.message, 'error');
  } finally {
    if (btn) {
      btn.disabled = false;
      if (labelEl) labelEl.textContent = oldLabel || '补全图标';
    }
  }
}

async function saveSoftware(e) {
  e.preventDefault();
  const id = document.getElementById('swFormId').value;
  const data = {
    name: document.getElementById('swFormName').value.trim(),
    category_id: parseInt(document.getElementById('swFormCategory').value),
    icon: document.getElementById('swFormIcon').value.trim(),
    desc: document.getElementById('swFormDesc').value.trim(),
    latest_ver: document.getElementById('swFormLatestVer').value.trim(),
    remark: document.getElementById('swFormRemark').value.trim(),
    status: parseInt(document.getElementById('swFormStatus').value)
  };

  try {
    let createdSoftwareId = null;
    if (id) {
      data.id = parseInt(id);
      await fetchAPI('/api/v1/software', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
      });
      showToast('软件更新成功', 'success');
    } else {
      const res = await fetchAPI('/api/v1/software', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
      });
      showToast('软件创建成功', 'success');
      if (res && res.data && res.data.id) {
        createdSoftwareId = res.data.id;
      }
    }
    closeModal('softwareModal');
    await loadAdminSoftwares();
    await loadStats();

    if (createdSoftwareId) {
      populateSoftwareSelects(createdSoftwareId);
    }
  } catch (err) {
    showToast(err.message, 'error');
  }
}

async function deleteSoftware(id) {
  const ok = await showConfirm({
    title: '删除软件确认',
    message: '确定要删除该软件吗？',
    tip: '⚠️ 点击【确认删除】将同步清除服务器磁盘上的对应安装包物理文件，此操作不可逆。',
    confirmText: '确认删除',
    cancelText: '取消',
    type: 'danger'
  });
  if (!ok) return;

  try {
    await fetchAPI(`/api/v1/software?id=${id}&delete_files=true`, { method: 'DELETE' });
    showToast('软件已删除', 'success');
    await loadAdminSoftwares();
    await loadAdminPackages();
    await loadStats();
  } catch (err) {
    showToast(err.message, 'error');
  }
}

async function cleanupEmptySoftwares() {
  const ok = await showConfirm({
    title: '清理空壳软件',
    message: '确定要清理所有失效/缺失安装包及空壳软件吗？',
    tip: '💡 此操作将自动移除状态为【文件缺失】的无源版本包，并同步下架清理无可用安装包的空壳软件条目。',
    confirmText: '开始清理',
    cancelText: '取消',
    type: 'warning'
  });
  if (!ok) return;
  try {
    const res = await fetchAPI('/api/v1/admin/software/cleanup-empty', { method: 'POST' });
    showToast(res.msg || '清理成功', 'success');
    await loadAdminSoftwares();
    await loadAdminPackages();
    await loadStats();
  } catch (err) {
    showToast('清理失败: ' + err.message, 'error');
  }
}

