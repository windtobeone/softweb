// SoftWeb Client JavaScript Library (Pure Offline & Vanilla JS)

// Theme Management
(function initTheme() {
  const savedTheme = localStorage.getItem('softweb_theme');
  const prefersDark = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;
  if (savedTheme === 'dark' || (!savedTheme && prefersDark)) {
    document.documentElement.classList.add('dark');
  } else {
    document.documentElement.classList.remove('dark');
  }
})();

function toggleTheme() {
  const isDark = document.documentElement.classList.toggle('dark');
  localStorage.setItem('softweb_theme', isDark ? 'dark' : 'light');
}

// Toast Notifications
function showToast(message, type = 'info') {
  let container = document.getElementById('toast-container');
  if (!container) {
    container = document.createElement('div');
    container.id = 'toast-container';
    container.className = 'toast-container';
    document.body.appendChild(container);
  }

  const toast = document.createElement('div');
  toast.className = 'toast';
  
  let icon = 'ℹ️';
  let border = 'var(--border-color)';
  if (type === 'success') {
    icon = '✅';
    border = 'var(--color-success)';
  } else if (type === 'error') {
    icon = '❌';
    border = 'var(--color-danger)';
  } else if (type === 'warning') {
    icon = '⚠️';
    border = 'var(--color-warning)';
  }

  toast.style.borderColor = border;
  toast.innerHTML = `<span>${icon}</span> <span>${message}</span>`;
  container.appendChild(toast);

  setTimeout(() => {
    toast.style.opacity = '0';
    toast.style.transition = 'opacity 0.3s ease';
    setTimeout(() => toast.remove(), 300);
  }, 2500);
}

// Copy SHA256 with 1.2s feedback transition
function copySHA256(text, btnElement) {
  if (!text) return;
  navigator.clipboard.writeText(text).then(() => {
    if (btnElement) {
      const originalHTML = btnElement.innerHTML;
      btnElement.innerHTML = `
        <svg class="w-5 h-5 text-success" fill="none" stroke="currentColor" viewBox="0 0 24 24">
          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 13l4 4L19 7"></path>
        </svg>
        <span class="text-xs text-success font-semibold">已复制</span>
      `;
      setTimeout(() => {
        btnElement.innerHTML = originalHTML;
      }, 1200);
    } else {
      showToast('SHA256 校验码已复制到剪贴板', 'success');
    }
  }).catch(err => {
    console.error('Copy failed:', err);
    showToast('复制失败，请手动选择复制', 'error');
  });
}

// API Helper
async function fetchAPI(url, options = {}) {
  try {
    const res = await fetch(url, {
      ...options,
      headers: {
        'Accept': 'application/json',
        ...(options.headers || {})
      }
    });

    const data = await res.json();
    if (!res.ok) {
      if (res.status === 401 && !url.includes('/auth/login') && !url.includes('/auth/me')) {
        window.location.href = '/login.html';
      }
      throw new Error(data.msg || `请求错误 (${res.status})`);
    }
    return data;
  } catch (err) {
    throw err;
  }
}

// Format Utilities
function getTagBadge(type) {
  switch (type) {
    case 1:
      return '<span class="badge badge-success">稳定版</span>';
    case 2:
      return '<span class="badge badge-warning">测试版 (Beta)</span>';
    case 3:
      return '<span class="badge badge-danger">已废弃</span>';
    default:
      return '<span class="badge badge-gray">未知</span>';
  }
}

function getFileStatusBadge(status) {
  switch (status) {
    case 1:
      return '<span class="badge badge-success">● 文件正常</span>';
    case 2:
      return '<span class="badge badge-danger">● 文件缺失</span>';
    case 3:
      return '<span class="badge badge-warning">● 哈希不匹配</span>';
    default:
      return '<span class="badge badge-gray">● 未知</span>';
  }
}
