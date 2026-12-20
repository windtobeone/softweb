// SoftWeb Admin Categories & Notices Management Module

// --- Categories ---
async function loadAdminCategories() {
  try {
    const res = await fetchAPI('/api/v1/admin/category/list');
    adminCategories = res.data || [];
    renderAdminCategoryTable();
    populateCategorySelects();
  } catch (err) {
    showToast('加载分类失败: ' + err.message, 'error');
  }
}

function renderAdminCategoryTable() {
  const tbody = document.getElementById('adminCategoryTableBody');
  tbody.innerHTML = '';
  adminCategories.forEach(c => {
    const cid = Number(c.id);
    const tr = document.createElement('tr');
    tr.innerHTML = `
      <td>${cid}</td>
      <td><b>${escapeHtml(c.name)}</b></td>
      <td>${Number(c.sort)}</td>
      <td>${c.status === 1 ? '<span class="badge badge-success">启用</span>' : '<span class="badge badge-danger">禁用</span>'}</td>
      <td style="text-align: right;">
        <div class="flex items-center justify-end gap-2">
          <button type="button" class="btn btn-secondary btn-sm" data-action="edit-cat" data-id="${cid}">编辑</button>
          <button type="button" class="btn btn-danger-tinted btn-sm" data-action="delete-cat" data-id="${cid}">删除</button>
        </div>
      </td>
    `;
    tbody.appendChild(tr);
  });
}

function openCategoryModal(cat = null) {
  document.getElementById('categoryModalTitle').innerText = cat ? '编辑分类' : '新建分类';
  document.getElementById('catFormId').value = cat ? cat.id : '';
  document.getElementById('catFormName').value = cat ? cat.name : '';
  document.getElementById('catFormSort').value = cat ? cat.sort : 0;
  document.getElementById('catFormStatus').value = cat ? cat.status : 1;
  document.getElementById('categoryModal').style.display = 'flex';
}

function editCategory(id) {
  const cat = adminCategories.find(c => c.id === id);
  if (cat) openCategoryModal(cat);
}

async function saveCategory(e) {
  e.preventDefault();
  const id = document.getElementById('catFormId').value;
  const data = {
    name: document.getElementById('catFormName').value.trim(),
    sort: parseInt(document.getElementById('catFormSort').value),
    status: parseInt(document.getElementById('catFormStatus').value)
  };

  try {
    if (id) {
      data.id = parseInt(id);
      await fetchAPI('/api/v1/category', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
      });
      showToast('分类修改成功', 'success');
    } else {
      await fetchAPI('/api/v1/category', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
      });
      showToast('分类创建成功', 'success');
    }
    closeModal('categoryModal');
    await loadAdminCategories();
    await loadStats();
  } catch (err) {
    showToast(err.message, 'error');
  }
}

async function deleteCategory(id) {
  const ok = await showConfirm({
    title: '删除分类',
    message: '确定要删除此分类吗？',
    tip: '💡 删除分类不会影响属于该分类的软件，但分类关联将被解绑。',
    confirmText: '确认删除',
    cancelText: '取消',
    type: 'danger'
  });
  if (!ok) return;
  try {
    await fetchAPI(`/api/v1/category?id=${id}`, { method: 'DELETE' });
    showToast('分类删除成功', 'success');
    await loadAdminCategories();
    await loadStats();
  } catch (err) {
    showToast(err.message, 'error');
  }
}

// --- Notices ---
async function loadAdminNotices() {
  try {
    const res = await fetchAPI('/api/v1/admin/notice/list');
    adminNotices = res.data || [];
    renderAdminNoticeTable();
  } catch (err) {
    showToast('加载公告失败: ' + err.message, 'error');
  }
}

function renderAdminNoticeTable() {
  const tbody = document.getElementById('adminNoticeTableBody');
  tbody.innerHTML = '';
  adminNotices.forEach(n => {
    const nid = Number(n.id);
    const tr = document.createElement('tr');
    tr.innerHTML = `
      <td>${nid}</td>
      <td>${escapeHtml(n.content)}</td>
      <td>${n.status === 1 ? '<span class="badge badge-success">展示</span>' : '<span class="badge badge-danger">隐藏</span>'}</td>
      <td class="text-xs text-muted">${escapeHtml((n.create_time || '').substring(0, 10))}</td>
      <td style="text-align: right;">
        <div class="flex items-center justify-end gap-2">
          <button type="button" class="btn btn-secondary btn-sm" data-action="edit-notice" data-id="${nid}">编辑</button>
          <button type="button" class="btn btn-danger-tinted btn-sm" data-action="delete-notice" data-id="${nid}">删除</button>
        </div>
      </td>
    `;
    tbody.appendChild(tr);
  });
}

function openNoticeModal(notice = null) {
  document.getElementById('noticeModalTitle').innerText = notice ? '编辑公告' : '发布公告';
  document.getElementById('noticeFormId').value = notice ? notice.id : '';
  document.getElementById('noticeFormContent').value = notice ? notice.content : '';
  document.getElementById('noticeFormStatus').value = notice ? notice.status : 1;
  document.getElementById('noticeModal').style.display = 'flex';
}

function editNotice(id) {
  const notice = adminNotices.find(n => n.id === id);
  if (notice) openNoticeModal(notice);
}

async function saveNotice(e) {
  e.preventDefault();
  const id = document.getElementById('noticeFormId').value;
  const data = {
    content: document.getElementById('noticeFormContent').value.trim(),
    status: parseInt(document.getElementById('noticeFormStatus').value)
  };

  try {
    if (id) {
      data.id = parseInt(id);
      await fetchAPI('/api/v1/notice', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
      });
      showToast('公告修改成功', 'success');
    } else {
      await fetchAPI('/api/v1/notice', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(data)
      });
      showToast('公告发布成功', 'success');
    }
    closeModal('noticeModal');
    await loadAdminNotices();
  } catch (err) {
    showToast(err.message, 'error');
  }
}

async function deleteNotice(id) {
  const ok = await showConfirm({
    title: '删除公告',
    message: '确定要删除此公告吗？',
    confirmText: '确认删除',
    cancelText: '取消',
    type: 'danger'
  });
  if (!ok) return;
  try {
    await fetchAPI(`/api/v1/notice?id=${id}`, { method: 'DELETE' });
    showToast('公告删除成功', 'success');
    await loadAdminNotices();
  } catch (err) {
    showToast(err.message, 'error');
  }
}

