// SoftWeb Admin Local Disk Scan, Batch Import & File Health Check Module

// --- Scan Local Files & Batch Import ---
let currentScannedFiles = [];
let currentScanFilter = 'all';

function openScanLocalModal() {
  document.getElementById('scanPathInput').value = '';
  document.getElementById('scanResultsContainer').style.display = 'none';
  document.getElementById('scanLoading').style.display = 'none';
  document.getElementById('scanMasterCheck').checked = false;
  document.getElementById('scanLocalModal').style.display = 'flex';
  currentScanFilter = 'all';
  runScanLocal();
}

function setScanFilter(filter) {
  currentScanFilter = filter;
  document.querySelectorAll('#scanResultsContainer .active-filter, #scanResultsContainer [id^="filter"]').forEach(b => {
    b.className = 'btn btn-secondary btn-sm';
  });
  if (filter === 'all') document.getElementById('filterAllBtn').className = 'btn btn-primary btn-sm';
  if (filter === 'new') document.getElementById('filterNewBtn').className = 'btn btn-primary btn-sm';
  if (filter === 'imported') document.getElementById('filterImportedBtn').className = 'btn btn-primary btn-sm';

  renderScannedFiles();
}

async function runScanLocal() {
  const path = document.getElementById('scanPathInput').value.trim();
  const loading = document.getElementById('scanLoading');
  const results = document.getElementById('scanResultsContainer');
  const startBtn = document.getElementById('startScanBtn');

  loading.style.display = 'block';
  results.style.display = 'none';
  startBtn.disabled = true;

  try {
    const res = await fetchAPI('/api/v1/package/scan-local', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ path })
    });

    currentScannedFiles = (res.data && res.data.files) ? res.data.files : [];

    const countAll = res.data.total_count || currentScannedFiles.length;
    const countNew = res.data.new_count || 0;
    const countImported = res.data.imported_count || 0;

    document.getElementById('countAll').innerText = countAll;
    document.getElementById('countNew').innerText = countNew;
    document.getElementById('countImported').innerText = countImported;

    if (countNew > 0 && countImported > 0) {
      setScanFilter('new');
    } else {
      setScanFilter('all');
    }

    results.style.display = 'block';
  } catch (err) {
    showToast('扫描失败: ' + err.message, 'error');
  } finally {
    loading.style.display = 'none';
    startBtn.disabled = false;
  }
}

function renderScannedFiles() {
  const tbody = document.getElementById('scanTableBody');
  tbody.innerHTML = '';

  let filtered = currentScannedFiles.map((file, idx) => ({ file, origIndex: idx }));
  if (currentScanFilter === 'new') {
    filtered = filtered.filter(item => !item.file.is_imported);
  } else if (currentScanFilter === 'imported') {
    filtered = filtered.filter(item => item.file.is_imported);
  }

  if (filtered.length === 0) {
    tbody.innerHTML = `<tr><td colspan="8" class="text-center text-muted py-6">此筛选条件下无文件</td></tr>`;
    updateScanSelectedCount();
    return;
  }

  filtered.forEach(({ file, origIndex }) => {
    const tr = document.createElement('tr');
    tr.dataset.index = origIndex;
    if (file.is_imported) {
      tr.style.opacity = '0.75';
    }

    const autoNewName = file.suggested_name || file.file_name.replace(/\.[^/.]+$/, '');
    let swOptions = `<option value="auto_new" ${file.matched_software_id === 0 ? 'selected' : ''}>✨ 自动新建: 「${escapeHtml(autoNewName)}」</option>`;

    adminSoftwares.forEach(sw => {
      const selected = (file.matched_software_id === sw.id) ? 'selected' : '';
      swOptions += `<option value="${Number(sw.id)}" ${selected}>${escapeHtml(sw.name)}</option>`;
    });

    let catOptions = '';
    adminCategories.forEach(cat => {
      catOptions += `<option value="${Number(cat.id)}">${escapeHtml(cat.name)}</option>`;
    });

    const isChecked = !file.is_imported;
    const statusBadge = file.is_imported
      ? `<span class="badge badge-gray" style="font-size: 0.7rem; padding: 0.1rem 0.3rem;">已入库 (${escapeHtml(file.imported_version || 'v1.0')})</span>`
      : `<span class="badge badge-success" style="font-size: 0.7rem; padding: 0.1rem 0.3rem;">待入库</span>`;

    tr.innerHTML = `
      <td style="text-align: center;">
        <input type="checkbox" class="scan-item-check" data-index="${origIndex}" ${isChecked ? 'checked' : ''}>
      </td>
      <td>
        <div class="font-medium text-xs text-primary" title="${escapeHtml(file.absolute_path)}">${escapeHtml(file.file_name)} ${statusBadge}</div>
        <div class="text-xs text-muted">${escapeHtml(file.size_str)}</div>
      </td>
      <td>
        <select class="form-select form-select-sm scan-item-sw" style="padding: 0.25rem 0.5rem; font-size: 0.75rem; width: 100%;">
          ${swOptions}
        </select>
      </td>
      <td>
        <select class="form-select form-select-sm scan-item-cat" style="padding: 0.25rem 0.5rem; font-size: 0.75rem; width: 100%;">
          ${catOptions}
        </select>
      </td>
      <td>
        <input type="text" class="form-input form-input-sm scan-item-ver" value="${escapeHtml(file.suggested_ver || '1.0.0')}" style="padding: 0.25rem 0.5rem; font-size: 0.75rem;">
      </td>
      <td>
        <select class="form-select form-select-sm scan-item-os" style="padding: 0.25rem 0.5rem; font-size: 0.75rem;">
          <option value="Windows" ${file.suggested_os === 'Windows' ? 'selected' : ''}>Windows</option>
          <option value="macOS" ${file.suggested_os === 'macOS' ? 'selected' : ''}>macOS</option>
          <option value="Linux" ${file.suggested_os === 'Linux' ? 'selected' : ''}>Linux</option>
          <option value="All" ${file.suggested_os === 'All' ? 'selected' : ''}>All 通用</option>
        </select>
      </td>
      <td>
        <select class="form-select form-select-sm scan-item-arch" style="padding: 0.25rem 0.5rem; font-size: 0.75rem;">
          ${getArchOptionsHTMLForOS(file.suggested_os || 'Windows', file.suggested_arch)}
        </select>
      </td>
      <td>
        <select class="form-select form-select-sm scan-item-tag" style="padding: 0.25rem 0.5rem; font-size: 0.75rem;">
          <option value="1">稳定版</option>
          <option value="2">测试版</option>
        </select>
      </td>
    `;
    tbody.appendChild(tr);
  });

  updateScanSelectedCount();
}

function toggleSelectAllScan(master) {
  document.querySelectorAll('#scanTableBody .scan-item-check').forEach(cb => {
    cb.checked = master.checked;
  });
  updateScanSelectedCount();
}

function updateScanSelectedCount() {
  const selected = document.querySelectorAll('#scanTableBody .scan-item-check:checked').length;
  document.getElementById('scanSelectedCountText').innerText = `当前勾选 ${selected} 个文件`;
  document.getElementById('confirmImportBtn').innerText = `⚡ 确认导入所选文件 (${selected})`;
  document.getElementById('confirmImportBtn').disabled = selected === 0;
}

async function submitBatchImport() {
  const checkedBoxes = Array.from(document.querySelectorAll('#scanTableBody .scan-item-check:checked'));
  if (checkedBoxes.length === 0) {
    showToast('请至少勾选一个待导入的文件', 'warning');
    return;
  }

  const moveFile = document.getElementById('scanMoveFilesCheck').checked;
  const items = [];

  for (const cb of checkedBoxes) {
    const tr = cb.closest('tr');
    const index = parseInt(cb.dataset.index);
    const file = currentScannedFiles[index];
    const swSelect = tr.querySelector('.scan-item-sw');
    const catSelect = tr.querySelector('.scan-item-cat');
    const verInput = tr.querySelector('.scan-item-ver');
    const osSelect = tr.querySelector('.scan-item-os');
    const archSelect = tr.querySelector('.scan-item-arch');
    const tagSelect = tr.querySelector('.scan-item-tag');

    const version = verInput.value.trim();
    if (!version) {
      showToast(`文件 "${file.file_name}" 版本号不能为空`, 'warning');
      verInput.focus();
      return;
    }

    let softwareId = 0;
    let softwareName = '';
    const categoryId = parseInt(catSelect.value) || 1;

    if (swSelect.value === 'auto_new') {
      softwareName = file.suggested_name || file.file_name.replace(/\.[^/.]+$/, '');
      softwareId = 0;
    } else {
      softwareId = parseInt(swSelect.value);
    }

    items.push({
      absolute_path: file.absolute_path,
      software_id: softwareId,
      software_name: softwareName,
      category_id: categoryId,
      version: version,
      os: osSelect.value,
      arch: archSelect.value,
      tag_type: parseInt(tagSelect.value),
      move_file: moveFile,
      changelog: '通过服务器本地磁盘直接扫描导入'
    });
  }

  const confirmBtn = document.getElementById('confirmImportBtn');
  confirmBtn.disabled = true;
  confirmBtn.innerText = '正在计算哈希并联动入库...';

  try {
    const res = await fetchAPI('/api/v1/package/import-local', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ items })
    });

    const successCount = res?.data?.success_count || 0;
    const failCount = res?.data?.fail_count || 0;
    const importErrors = Array.isArray(res?.data?.errors) ? res.data.errors : [];
    if (failCount > 0) {
      showToast(`批量导入部分失败：成功 ${successCount} 个，失败 ${failCount} 个`, 'warning');
      if (importErrors.length > 0) {
        showDetailModal('批量导入失败明细', importErrors.join('\n'));
      }
    } else {
      showToast(`批量导入成功！共入库 ${successCount} 个版本包`, 'success');
      closeModal('scanLocalModal');
    }
    await loadAdminSoftwares();
    await loadAdminPackages();
    await loadStats();
  } catch (err) {
    showToast('导入失败: ' + err.message, 'error');
  } finally {
    confirmBtn.disabled = false;
    updateScanSelectedCount();
  }
}

// --- Health Check ---
async function runHealthCheck() {
  const btn = document.getElementById('startHealthCheckBtn');
  const statusText = document.getElementById('healthCheckStatus');
  const resultsDiv = document.getElementById('healthResultsContainer');

  btn.disabled = true;
  statusText.innerText = '正在遍历磁盘并计算 SHA256 哈希校验...';

  try {
    const res = await fetchAPI('/api/v1/package/check-file', { method: 'POST' });
    const d = res.data;
    document.getElementById('healthTotal').innerText = d.total;
    document.getElementById('healthNormal').innerText = d.normal;
    document.getElementById('healthMissing').innerText = d.missing;
    document.getElementById('healthCorrupted').innerText = d.corrupted;

    resultsDiv.style.display = 'grid';
    statusText.innerText = '体检完成！';
    showToast('文件体检完成', 'success');
  } catch (err) {
    showToast('体检失败: ' + err.message, 'error');
    statusText.innerText = '体检失败';
  } finally {
    btn.disabled = false;
  }
}
