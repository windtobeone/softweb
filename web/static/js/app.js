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

// Toast Notifications (Component-Level Top-Center Floating Capsule)
function showToast(message, type = 'info') {
  let container = document.getElementById('toast-container');
  if (!container) {
    container = document.createElement('div');
    container.id = 'toast-container';
    container.className = 'toast-container';
    document.body.appendChild(container);
  }

  // 组件级内联强制锁定顶部居中位置（彻底免疫任何外部 CSS 浏览器缓存）
  container.style.cssText = 'position: fixed !important; top: 1.5rem !important; left: 50% !important; transform: translateX(-50%) !important; z-index: 99999 !important; display: flex !important; flex-direction: column !important; align-items: center !important; gap: 0.6rem !important; pointer-events: none !important; width: auto !important; max-width: 90vw !important;';

  const toast = document.createElement('div');
  toast.className = 'toast';
  
  let icon = 'ℹ️';
  let border = 'var(--border-color, #e5e7eb)';
  let bg = 'var(--bg-card, #ffffff)';
  if (type === 'success') {
    icon = '✅';
    border = 'var(--color-success, #10b981)';
  } else if (type === 'error') {
    icon = '❌';
    border = 'var(--color-danger, #ef4444)';
  } else if (type === 'warning') {
    icon = '⚠️';
    border = 'var(--color-warning, #f59e0b)';
  }

  toast.style.cssText = `
    pointer-events: auto !important;
    padding: 0.65rem 1.5rem !important;
    border-radius: 9999px !important;
    background-color: ${bg} !important;
    border: 1px solid ${border} !important;
    box-shadow: 0 10px 25px -3px rgba(0, 0, 0, 0.18), 0 4px 6px -2px rgba(0, 0, 0, 0.08) !important;
    display: inline-flex !important;
    align-items: center !important;
    gap: 0.5rem !important;
    font-size: 0.875rem !important;
    font-weight: 500 !important;
    backdrop-filter: blur(8px) !important;
    transform: translateY(-20px) scale(0.96);
    opacity: 0;
    transition: all 0.25s cubic-bezier(0.16, 1, 0.3, 1) !important;
  `;
  
  toast.innerHTML = `<span style="font-size: 1rem; line-height: 1;">${icon}</span> <span>${message}</span>`;
  container.appendChild(toast);

  // 触发入场平滑过渡
  requestAnimationFrame(() => {
    toast.style.transform = 'translateY(0) scale(1)';
    toast.style.opacity = '1';
  });

  setTimeout(() => {
    toast.style.opacity = '0';
    toast.style.transform = 'translateY(-16px) scale(0.95)';
    toast.style.transition = 'all 0.22s cubic-bezier(0.4, 0, 1, 1)';
    setTimeout(() => toast.remove(), 220);
  }, 2600);
}



// Copy SHA256 with robust dual-mode fallback (Secure Contexts + execCommand) and 1.2s feedback transition
function copySHA256(text, btnElement) {
  if (!text) return;

  function onSuccess() {
    if (btnElement) {
      const originalHTML = btnElement.innerHTML;
      btnElement.innerHTML = `
        <span class="text-xs text-success font-bold">✓ 已复制</span>
      `;
      setTimeout(() => {
        btnElement.innerHTML = originalHTML;
      }, 1200);
    }
    showToast('SHA256 校验码已复制到剪贴板', 'success');
  }

  function fallbackCopy() {
    try {
      const textArea = document.createElement('textarea');
      textArea.value = text;
      textArea.style.position = 'fixed';
      textArea.style.left = '-9999px';
      textArea.style.top = '0';
      textArea.style.opacity = '0';
      document.body.appendChild(textArea);
      textArea.focus();
      textArea.select();
      const successful = document.execCommand('copy');
      document.body.removeChild(textArea);
      if (successful) {
        onSuccess();
      } else {
        showToast('复制失败，请手动选择复制', 'error');
      }
    } catch (err) {
      console.error('Fallback copy failed:', err);
      showToast('复制失败，请手动选择复制', 'error');
    }
  }

  if (navigator.clipboard && window.isSecureContext) {
    navigator.clipboard.writeText(text).then(onSuccess).catch(() => fallbackCopy());
  } else {
    fallbackCopy();
  }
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

    const contentType = res.headers.get('content-type') || '';
    let data;
    if (contentType.includes('application/json')) {
      data = await res.json();
    } else {
      const text = await res.text();
      try {
        data = JSON.parse(text);
      } catch (_) {
        data = { msg: text || `HTTP ${res.status}` };
      }
    }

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
