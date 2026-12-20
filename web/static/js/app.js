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

  container.style.cssText = 'position: fixed !important; top: 1.5rem !important; left: 50% !important; transform: translateX(-50%) !important; z-index: 99999 !important; display: flex !important; flex-direction: column !important; align-items: center !important; gap: 0.6rem !important; pointer-events: none !important; width: auto !important; max-width: 90vw !important;';

  // 单条替换模式：新提示立即顶掉旧提示，避免屏幕正中垂直排队堆叠
  if (window.__softwebToastTimer) {
    clearTimeout(window.__softwebToastTimer);
    window.__softwebToastTimer = null;
  }
  container.querySelectorAll('.toast').forEach(el => el.remove());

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
  
  toast.textContent = '';
  const iconSpan = document.createElement('span');
  iconSpan.style.cssText = 'font-size: 1rem; line-height: 1;';
  iconSpan.textContent = icon;
  const msgSpan = document.createElement('span');
  msgSpan.textContent = message == null ? '' : String(message);
  toast.appendChild(iconSpan);
  toast.appendChild(msgSpan);
  container.appendChild(toast);

  requestAnimationFrame(() => {
    toast.style.transform = 'translateY(0) scale(1)';
    toast.style.opacity = '1';
  });

  window.__softwebToastTimer = setTimeout(() => {
    toast.style.opacity = '0';
    toast.style.transform = 'translateY(-16px) scale(0.95)';
    toast.style.transition = 'all 0.22s cubic-bezier(0.4, 0, 1, 1)';
    setTimeout(() => toast.remove(), 220);
    window.__softwebToastTimer = null;
  }, 2600);
}

function escapeHtml(str) {
  if (str === null || str === undefined) return '';
  return String(str)
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#039;');
}

function sanitizeUrl(rawUrl, allowRelative = true) {
  if (!rawUrl || typeof rawUrl !== 'string') return '';
  const trimmed = rawUrl.trim();
  if (!trimmed) return '';
  if (allowRelative && trimmed.startsWith('/') && !trimmed.startsWith('//')) {
    return trimmed;
  }
  try {
    const parsed = new URL(trimmed, window.location.origin);
    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
      return trimmed;
    }
  } catch (_) {
    return '';
  }
  return '';
}

function hydrateFallbackImages(root) {
  const scope = root || document;
  scope.querySelectorAll('img[data-fallback-initials]').forEach((img) => {
    if (img.dataset.fallbackBound === '1') return;
    img.dataset.fallbackBound = '1';
    img.addEventListener('error', () => {
      const fallback = document.createElement('div');
      fallback.style.width = img.dataset.fallbackWidth || '100%';
      fallback.style.height = img.dataset.fallbackHeight || '100%';
      if (img.dataset.fallbackRadius) fallback.style.borderRadius = img.dataset.fallbackRadius;
      if (img.dataset.fallbackBorder) fallback.style.border = img.dataset.fallbackBorder;
      fallback.style.background = img.dataset.fallbackBg || 'var(--apple-surface, #f5f5f7)';
      fallback.style.color = img.dataset.fallbackColor || '#ffffff';
      fallback.style.display = 'flex';
      fallback.style.alignItems = 'center';
      fallback.style.justifyContent = 'center';
      fallback.style.fontSize = img.dataset.fallbackFont || '1rem';
      fallback.style.fontWeight = '700';
      fallback.textContent = img.dataset.fallbackInitials || 'SW';
      img.replaceWith(fallback);
    }, { once: true });
  });
}

// Universal Clipboard Copy with LAN HTTP & Legacy Browser Fallback
function copyToClipboard(text) {
  if (navigator.clipboard && window.isSecureContext) {
    return navigator.clipboard.writeText(text);
  }
  return new Promise((resolve, reject) => {
    try {
      const textArea = document.createElement("textarea");
      textArea.value = text;
      textArea.style.position = "fixed";
      textArea.style.left = "-999999px";
      textArea.style.top = "-999999px";
      textArea.setAttribute("readonly", "");
      document.body.appendChild(textArea);
      textArea.focus();
      textArea.select();
      const successful = document.execCommand('copy');
      textArea.remove();
      if (successful) {
        resolve();
      } else {
        reject(new Error('execCommand returned false'));
      }
    } catch (err) {
      reject(err);
    }
  });
}

// --- Unified Promise-based Modal Confirm & Alert Dialogs ---
function showConfirm(options) {
  let opts = {};
  if (typeof options === 'string') {
    opts = { message: options };
  } else {
    opts = Object.assign({}, options);
  }

  const {
    title = '操作确认',
    message = '确定要执行此操作吗？',
    tip = '',
    confirmText = '确定',
    cancelText = '取消',
    type = 'danger', // 'danger' | 'warning' | 'info' | 'primary'
    icon = ''
  } = opts;

  return new Promise((resolve) => {
    const existing = document.getElementById('sw-confirm-overlay');
    if (existing) existing.remove();

    const overlay = document.createElement('div');
    overlay.id = 'sw-confirm-overlay';
    overlay.className = 'modal-backdrop';
    overlay.style.cssText = `
      position: fixed !important;
      inset: 0 !important;
      background: rgba(0, 0, 0, 0.55) !important;
      backdrop-filter: blur(4px) !important;
      z-index: 100000 !important;
      display: flex !important;
      align-items: center !important;
      justify-content: center !important;
      padding: 1rem !important;
      opacity: 0;
      transition: opacity 0.2s cubic-bezier(0.16, 1, 0.3, 1) !important;
    `;

    let iconSymbol = icon;
    let confirmBtnClass = 'btn-primary';
    let iconBg = 'var(--bg-subtle, #f3f4f6)';
    let iconColor = 'var(--text-main, #111827)';

    if (type === 'danger') {
      if (!iconSymbol) iconSymbol = '🗑️';
      confirmBtnClass = 'btn-danger';
      iconBg = 'rgba(239, 68, 68, 0.12)';
      iconColor = 'var(--color-danger, #ef4444)';
    } else if (type === 'warning') {
      if (!iconSymbol) iconSymbol = '⚠️';
      confirmBtnClass = 'btn-warning';
      iconBg = 'rgba(245, 158, 11, 0.12)';
      iconColor = 'var(--color-warning, #f59e0b)';
    } else {
      if (!iconSymbol) iconSymbol = 'ℹ️';
      confirmBtnClass = 'btn-primary';
      iconBg = 'rgba(59, 130, 246, 0.12)';
      iconColor = 'var(--color-primary, #3b82f6)';
    }

    const modal = document.createElement('div');
    modal.className = 'card';
    modal.style.cssText = `
      width: 100% !important;
      max-width: 460px !important;
      padding: 1.85rem !important;
      border-radius: 1.15rem !important;
      box-shadow: 0 25px 45px -8px rgba(0, 0, 0, 0.32), 0 12px 16px -6px rgba(0, 0, 0, 0.12) !important;
      border: 1px solid var(--border-color, #e5e7eb) !important;
      background: var(--bg-card, #ffffff) !important;
      transform: scale(0.92) translateY(12px);
      transition: all 0.22s cubic-bezier(0.16, 1, 0.3, 1) !important;
    `;

    const formattedMsg = escapeHtml(message == null ? '' : String(message))
      .replace(/\n\n/g, '<div class="my-2"></div>')
      .replace(/\n/g, '<br/>');

    modal.innerHTML = `
      <div class="flex items-start gap-4" style="margin-bottom: 1.25rem;">
        <div style="width: 2.9rem; height: 2.9rem; border-radius: 0.85rem; background: ${iconBg}; color: ${iconColor}; display: flex; align-items: center; justify-content: center; font-size: 1.4rem; flex-shrink: 0;">
          ${escapeHtml(iconSymbol)}
        </div>
        <div class="flex-1 min-w-0" style="padding-top: 0.1rem;">
          <h3 class="font-bold text-main mb-1.5" style="line-height: 1.35; font-size: 1.05rem;">${escapeHtml(title)}</h3>
          <div class="text-sm text-muted leading-relaxed" style="word-break: break-word; line-height: 1.6; margin-top: 0.35rem;">${formattedMsg}</div>
        </div>
      </div>
      ${tip ? `
        <div style="padding: 0.85rem 1.15rem; margin-bottom: 1.35rem; border-radius: 0.75rem !important; background: var(--bg-subtle, rgba(0, 0, 0, 0.03)); border: 1px solid var(--border-color, #e2e8f0); color: var(--text-muted, #64748b); font-size: 0.8rem; line-height: 1.6; word-break: break-word;">
          ${escapeHtml(tip)}
        </div>
      ` : ''}
      <div class="flex items-center justify-end" style="gap: 1rem !important; margin-top: 1.45rem !important;">
        ${cancelText ? `<button type="button" class="btn btn-secondary" id="sw-confirm-cancel-btn" style="min-width: 5.2rem; padding: 0.52rem 1.2rem; border-radius: 0.6rem !important; font-size: 0.875rem;">${escapeHtml(cancelText)}</button>` : ''}
        <button type="button" class="btn ${confirmBtnClass}" id="sw-confirm-ok-btn" style="min-width: 5.6rem; padding: 0.52rem 1.3rem; border-radius: 0.6rem !important; font-weight: 600; font-size: 0.875rem;">${escapeHtml(confirmText)}</button>
      </div>
    `;

    overlay.appendChild(modal);
    document.body.appendChild(overlay);

    requestAnimationFrame(() => {
      overlay.style.opacity = '1';
      modal.style.transform = 'scale(1) translateY(0)';
    });

    function cleanup(result) {
      overlay.style.opacity = '0';
      modal.style.transform = 'scale(0.95) translateY(10px)';
      setTimeout(() => {
        if (overlay.parentNode) overlay.parentNode.removeChild(overlay);
        document.removeEventListener('keydown', handleKey);
        resolve(result);
      }, 180);
    }

    function handleKey(e) {
      if (e.key === 'Escape') {
        cleanup(false);
      } else if (e.key === 'Enter') {
        cleanup(true);
      }
    }

    document.addEventListener('keydown', handleKey);
    overlay.addEventListener('click', (e) => {
      if (e.target === overlay) cleanup(false);
    });
    const cancelBtn = modal.querySelector('#sw-confirm-cancel-btn');
    if (cancelBtn) cancelBtn.addEventListener('click', () => cleanup(false));
    modal.querySelector('#sw-confirm-ok-btn').addEventListener('click', () => cleanup(true));

    setTimeout(() => {
      const okBtn = modal.querySelector('#sw-confirm-ok-btn');
      if (okBtn) okBtn.focus();
    }, 50);
  });
}

function showAlert(message, title = '系统提示', type = 'info') {
  return showConfirm({
    title: title,
    message: message,
    cancelText: '',
    confirmText: '我知道了',
    type: type
  });
}

function showPrompt(options) {
  let opts = {};
  if (typeof options === 'string') {
    opts = { title: options };
  } else {
    opts = Object.assign({}, options);
  }

  const {
    title = '请输入内容',
    message = '',
    placeholder = '请输入...',
    defaultValue = '',
    tip = '',
    confirmText = '确定',
    cancelText = '取消',
    icon = '✏️',
    inputType = 'text'
  } = opts;

  return new Promise((resolve) => {
    const existing = document.getElementById('sw-prompt-overlay');
    if (existing) existing.remove();

    const overlay = document.createElement('div');
    overlay.id = 'sw-prompt-overlay';
    overlay.className = 'modal-backdrop';
    overlay.style.cssText = `
      position: fixed !important;
      inset: 0 !important;
      background: rgba(0, 0, 0, 0.6) !important;
      backdrop-filter: blur(4px) !important;
      z-index: 120000 !important;
      display: flex !important;
      align-items: center !important;
      justify-content: center !important;
      padding: 1rem !important;
      opacity: 0;
      transition: opacity 0.2s cubic-bezier(0.16, 1, 0.3, 1) !important;
    `;

    const modal = document.createElement('div');
    modal.className = 'card';
    modal.style.cssText = `
      width: 100% !important;
      max-width: 460px !important;
      padding: 1.85rem !important;
      border-radius: 1.15rem !important;
      box-shadow: 0 25px 45px -8px rgba(0, 0, 0, 0.32), 0 12px 16px -6px rgba(0, 0, 0, 0.12) !important;
      border: 1px solid var(--border-color, #e5e7eb) !important;
      background: var(--bg-card, #ffffff) !important;
      transform: scale(0.92) translateY(12px);
      transition: all 0.22s cubic-bezier(0.16, 1, 0.3, 1) !important;
    `;

    const safeInputType = ['text', 'password', 'number', 'url', 'email'].includes(inputType) ? inputType : 'text';
    modal.innerHTML = `
      <div class="flex items-start gap-4" style="margin-bottom: 1.25rem;">
        <div style="width: 2.9rem; height: 2.9rem; border-radius: 0.85rem; background: rgba(59, 130, 246, 0.12); color: var(--color-primary, #3b82f6); display: flex; align-items: center; justify-content: center; font-size: 1.4rem; flex-shrink: 0;">
          ${escapeHtml(icon)}
        </div>
        <div class="flex-1 min-w-0" style="padding-top: 0.1rem;">
          <h3 class="font-bold text-main mb-1.5" style="line-height: 1.35; font-size: 1.05rem;">${escapeHtml(title)}</h3>
          ${message ? `<div class="text-sm text-muted leading-relaxed" style="word-break: break-word; line-height: 1.6; margin-top: 0.35rem;">${escapeHtml(message)}</div>` : ''}
        </div>
      </div>
      <div style="margin-bottom: 1.25rem;">
        <input type="${safeInputType}" id="sw-prompt-input" class="form-input w-full" style="width: 100%; border-radius: 0.65rem; padding: 0.65rem 0.85rem; font-size: 0.9rem;" placeholder="${escapeHtml(placeholder)}" value="${escapeHtml(defaultValue)}">
      </div>
      ${tip ? `
        <div style="padding: 0.85rem 1.15rem; margin-bottom: 1.35rem; border-radius: 0.75rem !important; background: var(--bg-subtle, rgba(0, 0, 0, 0.03)); border: 1px solid var(--border-color, #e2e8f0); color: var(--text-muted, #64748b); font-size: 0.8rem; line-height: 1.6; word-break: break-word;">
          ${escapeHtml(tip)}
        </div>
      ` : ''}
      <div class="flex items-center justify-end" style="gap: 1rem !important; margin-top: 1.45rem !important;">
        ${cancelText ? `<button type="button" class="btn btn-secondary" id="sw-prompt-cancel-btn" style="min-width: 5.2rem; padding: 0.52rem 1.2rem; border-radius: 0.6rem !important; font-size: 0.875rem;">${escapeHtml(cancelText)}</button>` : ''}
        <button type="button" class="btn btn-primary" id="sw-prompt-ok-btn" style="min-width: 5.6rem; padding: 0.52rem 1.3rem; border-radius: 0.6rem !important; font-weight: 600; font-size: 0.875rem;">${escapeHtml(confirmText)}</button>
      </div>
    `;

    overlay.appendChild(modal);
    document.body.appendChild(overlay);

    const input = modal.querySelector('#sw-prompt-input');

    requestAnimationFrame(() => {
      overlay.style.opacity = '1';
      modal.style.transform = 'scale(1) translateY(0)';
      if (input) {
        input.focus();
        input.select();
      }
    });

    function cleanup(result) {
      overlay.style.opacity = '0';
      modal.style.transform = 'scale(0.95) translateY(12px)';
      setTimeout(() => {
        if (overlay.parentNode) overlay.parentNode.removeChild(overlay);
        document.removeEventListener('keydown', handleKey);
        resolve(result);
      }, 180);
    }

    function handleKey(e) {
      if (e.key === 'Escape') {
        cleanup(null);
      } else if (e.key === 'Enter') {
        cleanup(input ? input.value.trim() : '');
      }
    }

    document.addEventListener('keydown', handleKey);
    overlay.addEventListener('click', (e) => {
      if (e.target === overlay) cleanup(null);
    });
    const cancelBtn = modal.querySelector('#sw-prompt-cancel-btn');
    if (cancelBtn) cancelBtn.addEventListener('click', () => cleanup(null));
    modal.querySelector('#sw-prompt-ok-btn').addEventListener('click', () => {
      cleanup(input ? input.value.trim() : '');
    });
  });
}

function showDetailModal(title, content) {
  const existing = document.getElementById('sw-detail-overlay');
  if (existing) existing.remove();

  const overlay = document.createElement('div');
  overlay.id = 'sw-detail-overlay';
  overlay.className = 'modal-backdrop';
  overlay.style.cssText = `
    position: fixed !important;
    inset: 0 !important;
    background: rgba(0, 0, 0, 0.6) !important;
    backdrop-filter: blur(4px) !important;
    z-index: 100000 !important;
    display: flex !important;
    align-items: center !important;
    justify-content: center !important;
    padding: 1rem !important;
    opacity: 0;
    transition: opacity 0.2s cubic-bezier(0.16, 1, 0.3, 1) !important;
  `;

  const modal = document.createElement('div');
  modal.className = 'card';
  modal.style.cssText = `
    width: 100% !important;
    max-width: 580px !important;
    padding: 1.85rem !important;
    border-radius: 1.15rem !important;
    box-shadow: 0 25px 45px -8px rgba(0, 0, 0, 0.32), 0 12px 16px -6px rgba(0, 0, 0, 0.12) !important;
    border: 1px solid var(--border-color, #e5e7eb) !important;
    background: var(--bg-card, #ffffff) !important;
    transform: scale(0.92) translateY(12px);
    transition: all 0.22s cubic-bezier(0.16, 1, 0.3, 1) !important;
  `;

  modal.innerHTML = `
    <div class="flex items-center justify-between pb-3.5 mb-4 border-b" style="border-color: var(--border-color, #e2e8f0);">
      <div class="flex items-center gap-2.5 font-bold text-base text-main" style="font-size: 1.05rem;">
        <span style="font-size: 1.25rem;">📜</span>
        <span>${escapeHtml(title)}</span>
      </div>
      <button class="btn btn-secondary btn-sm" id="sw-detail-close-x" style="padding: 0.25rem 0.6rem; border-radius: 0.5rem;">✕</button>
    </div>
    <div style="margin-bottom: 1.35rem;">
      <pre class="p-3.5 font-mono text-xs overflow-x-auto select-all" style="border-radius: 0.75rem !important; background: var(--bg-subtle, #0f172a); color: var(--color-danger, #ef4444); max-height: 280px; white-space: pre-wrap; word-break: break-all; line-height: 1.65; border: 1px solid var(--border-color, #334155);">${escapeHtml(content)}</pre>
    </div>
    <div class="flex items-center justify-end" style="gap: 1rem !important; margin-top: 1.45rem !important;">
      <button type="button" class="btn btn-secondary" id="sw-detail-copy-btn" style="border-radius: 0.6rem !important; padding: 0.52rem 1.2rem; font-size: 0.85rem;">📋 复制内容</button>
      <button type="button" class="btn btn-primary" id="sw-detail-close-btn" style="min-width: 5.2rem; border-radius: 0.6rem !important; padding: 0.52rem 1.3rem; font-size: 0.85rem; font-weight: 600;">关闭</button>
    </div>
  `;

  overlay.appendChild(modal);
  document.body.appendChild(overlay);

  requestAnimationFrame(() => {
    overlay.style.opacity = '1';
    modal.style.transform = 'scale(1) translateY(0)';
  });

  function close() {
    overlay.style.opacity = '0';
    modal.style.transform = 'scale(0.95) translateY(10px)';
    setTimeout(() => {
      if (overlay.parentNode) overlay.parentNode.removeChild(overlay);
    }, 180);
  }

  overlay.addEventListener('click', (e) => {
    if (e.target === overlay) close();
  });
  modal.querySelector('#sw-detail-close-x').addEventListener('click', close);
  modal.querySelector('#sw-detail-close-btn').addEventListener('click', close);
  modal.querySelector('#sw-detail-copy-btn').addEventListener('click', (e) => {
    copySHA256(content, e.currentTarget);
  });
}

// Copy SHA256 (or custom label) using unified copyToClipboard with 1.2s feedback
function copySHA256(text, btnElement, label = 'SHA256 校验码') {
  if (!text) return;

  copyToClipboard(text).then(() => {
    if (btnElement) {
      const originalNodes = Array.from(btnElement.childNodes).map(n => n.cloneNode(true));
      btnElement.textContent = '';
      const okSpan = document.createElement('span');
      okSpan.className = 'text-xs text-success font-bold';
      okSpan.textContent = '✓ 已复制';
      btnElement.appendChild(okSpan);
      setTimeout(() => {
        btnElement.textContent = '';
        originalNodes.forEach(n => btnElement.appendChild(n));
      }, 1200);
    }
    showToast(`${label}已复制到剪贴板`, 'success');
  }).catch(() => {
    showToast('复制失败，请手动选择复制', 'error');
  });
}

// API Helper (Relies strictly on HttpOnly session cookie; never persists bearer tokens in localStorage)
async function fetchAPI(url, options = {}) {
  try {
    const headers = {
      'Accept': 'application/json',
      ...(options.headers || {})
    };

    const res = await fetch(url, {
      credentials: 'same-origin',
      ...options,
      headers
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
        try { localStorage.removeItem('softweb_token'); } catch (_) {}
        if (typeof window.cleanupAdminSessionState === 'function') {
          window.cleanupAdminSessionState();
        }
        if (!window.__softwebRedirectingToLogin) {
          window.__softwebRedirectingToLogin = true;
          window.location.href = '/login.html';
        }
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

// Pinyin & Fuzzy Match Utilities (ES-Style Pinyin Matcher with Highlighting)
const PinyinUtil = (function() {
  const groups = {
    'a': '阿啊腌埃哀哎唉皑癌蔼矮艾爱隘碍鞍氨胺安暗岸案按',
    'b': '八巴拔跋把靶坝爸霸摆板版办半帮邦榜磅包饱宝抱豹报暴爆杯悲北贝备倍被本奔笨崩逼鼻笔闭碧壁避编便变标表憋别瘪宾彬柄冰丙病拨播波博薄捕补部不布伴蚌保堡鲍钡狈碑比彼鄙币必毕辟臂璧遍鳖饼屏兵并伯帛舶脖膊菠卜哺步怖簿百白拜败',
    'c': '嚓擦猜裁材财踩采彩菜餐残蚕惨灿仓苍舱藏操糙槽曹草册侧策测层叉插查茶察差拆柴豺产阐单颤缠常长偿尝倡畅抄钞巢超朝潮吵炒车扯彻撤澈沉陈晨忱衬称成城乘盛程惩诚承骋吃痴迟持匙池赤尺齿斥充冲重虫抽愁筹酬丑瞅初除出厨触处川传穿船床闯吹炊垂锤春纯唇醇戳此次从匆囱粗促催脆翠村存寸挫错词辞磁雌瓷赐丛厕蹭茬碴搀蝉馋唱掣郴尘臣沈创窗蠢',
    'd': '哒搭达打大呆贷怠代带待袋单担耽丹胆淡蛋氮当挡党荡刀倒导岛蹈到盗道德得登灯等邓低堤滴狄笛敌抵底递第弟帝殿滇颠点典电店垫惦叼雕吊钓调爹跌迭谍叠丁顶订定丢东冬懂动冻栋抖斗陡豆督读堵赌度渡短端段断缎锻堆队对兑吨敦墩蹲盾顿多夺朵舵惰兜毒睹镀堕捣稻的瞪凳迪鼎盯叮钉掉蝶独杜肚投',
    'e': '妸婀讹俄额鹅娥恶饿扼鳄遏噩恩儿而尔耳二',
    'f': '发乏伐罚帆番凡繁反返泛范贩方坊芳防房仿访放非飞肥匪诽废沸费分份芬粉奋奉丰风封疯枫峰锋蜂逢冯缝佛否夫肤孵伏扶浮符幅福抚府斧辅父附负复赴副赋服覆饭妨纺吠吩纷愤粪讽凤芙腐妇咐阜富',
    'g': '旮该改概盖溉甘竿柑肝赶敢感干赣冈刚缸纲岗港杠高膏糕搞稿告戈鸽割格阁革葛隔个各给根跟更耕耿庚埂公工弓功攻供躬宫巩共贡勾钩沟苟狗够构购估孤姑沽古谷股骨蛊鼓固故顾瓜刮挂拐怪关观官冠馆管贯惯灌广光归龟规硅轨鬼柜贵桂滚棍国果裹过丐钙钢羔蛤铬辜菇雇寡逛跪辊锅',
    'h': '哈咳海孩害焊邯含函涵寒罕喊汉汗旱憾号浩毫豪好壕耗呵喝合何和河核荷涸盒褐赫贺鹤黑嘿痕很恨哼横衡恒轰哄烘红宏洪虹泓候后厚喉吼呼忽乎壶狐胡湖葫瑚虎唬互户护花华滑画化话怀淮坏欢还环缓幻唤患荒皇黄晃谎灰恢挥辉回毁悔汇会贿惠晦慧绘昏婚浑混活火伙货获霍惑韩慌磺蝗簧讳诲秽魂或',
    'j': '讥击饥圾机肌鸡奇积基姬绩激吉及级即极急疾集籍几己挤脊计记纪技系忌际济继寂寄加夹佳家嘉甲钾价驾架稼奸尖坚间肩兼歼剪减简见建健剑件渐荐鉴践焦胶交椒蕉角脚狡缴叫教轿较接街阶皆节劫竭洁结解届介戒借巾斤今金津筋仅紧锦尽进近劲浸禁京经荆茎惊精睛景井静敬境竟净纠揪究九久酒旧救就舅居拘局桔菊咀举矩句巨拒具俱剧惧据锯捐卷倦决绝觉嚼掘军均菌晶键界',
    'k': '咔咖卡开慨刊勘坎砍看康慷扛考烤靠科棵颗壳渴刻客课肯啃空孔恐控口扣寇苦库裤哭窟酷垮夸快块宽款狂况亏盔窥魁愧溃坤昆捆困阔扩跨筐框',
    'l': '垃拉啦喇腊蜡辣来莱赖兰拦栏蓝篮览懒烂郎狼廊浪捞劳老牢酪烙唠勒乐雷擂蕾累泪冷楞梨离漓莉黎篱礼理李里力历立丽利励例俩联连莲帘链凉良粮量亮辆僚疗聊辽料列劣猎裂林临邻拎灵凌龄陵领令另溜刘流留琉硫柳六龙隆笼聋垄弄楼娄漏搂炉庐芦颅鲁陆录鹿禄路露乱卵轮沦罗萝逻螺裸落络侣涟脸练炼恋梁嘹铃榴篓律虑绿峦孪轮伦论锣箩骡',
    'm': '妈麻玛码蚂马骂吗埋买麦卖迈蛮瞒满慢漫忙盲茫芒矛毛茅锚卯茂冒贸帽么没枚梅眉煤霉每美妹昧魅门闷们萌蒙盟猛锰梦咪迷谜米眯密秘蜜觅棉眠免勉面苗描秒妙灭民敏名明鸣命摸模蘑膜磨抹末莫墨默谋某木目沐牧募幕墓暮猫摹万沫',
    'n': '拏拿哪那钠纳娜男南难囊脑恼闹内馁妮尼泥拟逆匿年粘鸟捏聂啮宁拧泞浓农弄奴努怒女暖虐挪懦糯你念娘弩诺',
    'o': '噢哦欧偶呕沤',
    'p': '妑趴扒爬怕拍排牌攀盘判盼胖乓旁剖跑抛炮袍泡胚陪培赔配佩盆喷膨朋澎蓬棚篷鹏皮疲脾匹僻片偏篇漂飘票撇瞥品乒平评屏萍瓶婆破魄扑铺葡蒲朴普谱瀑啤批坯披劈颇迫',
    'q': '七妻沏期戚漆齐其奇棋旗企岂启起气弃汽砌恰千迁牵铅前钱潜浅遣欠枪腔强墙抢悄桥乔侨巧鞘切窃亲侵芹琴禽勤青氢轻倾清晴情顷请庆祝求球区曲驱屈躯取娶去趣圈全权泉拳犬劝缺却雀确群欺歧骑乞器契乾蔷瞧穷券',
    'r': '呥然燃染嚷壤让饶扰绕惹热人仁忍韧任认扔日容绒荣融冗柔揉肉儒孺如乳辱入软锐瑞润若弱茸',
    's': '扨撒洒塞赛三伞散桑丧扫嫂骚色涩森僧杀沙纱砂傻煞厦晒山杉扇衫善陕闪擅伤商赏上尚梢烧稍少绍哨蛇舌舍设社射涉摄申身伸深神沈审婶甚慎生声升胜省绳圣盛师狮失湿诗十石时识实食拾蚀使始史驶矢市示士世仕式事侍誓适室释收手首受寿售授兽瘦书抒枢叔殊输舒蔬淑熟暑薯属鼠术数束树竖刷耍衰摔甩帅栓霜双爽水税睡吮顺瞬说私司丝斯撕死四似饲寺肆松耸宋诵送搜艘擞苏俗诉肃素塑速宿缩岁碎孙损笋梭锁所啥晌勺守梳势视饰溯酸蒜算',
    't': '它挞塌拓踏胎台苔抬态泰酞贪摊滩坛谈痰毯坦炭探汤唐堂塘烫涛掏滔桃陶淘萄逃讨套特藤疼梯踢提题蹄啼体剃惕替天添田填甜舔条跳贴铁厅听廷亭庭挺通同桐铜统痛偷头透凸突图徒途涂屠土吐兔团推退蜕腿褪吞拖脱托驮驼妥椭太糖筒腾',
    'w': '穵挖哇蛙娃瓦歪外弯湾玩顽挽晚碗万腕汪亡王网往忘旺望危威微巍韦围违唯维伟伪尾纬委卫未味畏位胃谓喂慰魏温闻文纹稳问翁嗡窝我涡卧握沃屋巫乌污呜武五舞务物勿戊误洼袜伍侮悟雾',
    'x': '夕西吸希昔析息悉惜稀溪锡熄膝喜洗戏系细隙虾瞎峡狭夏下吓仙先纤鲜闲弦贤咸衔显险选现线限宪相香乡箱降祥详享响想向项象像橡萧硝销消霄小晓孝校笑效肖楔些歇鞋协斜携挟写泄泻卸屑械谢心辛新欣信星腥猩刑形型行醒杏性凶兄匈汹胸休修秀羞朽嗅叙序续恤蓄宣悬玄癣靴学穴雪血熏循旬询寻巡训迅讯逊',
    'y': '丫压呀鸭牙芽崖雅哑亚讶咽烟盐严研岩延炎沿言颜掩眼演厌雁宴样验秧扬羊阳洋仰养氧痒夭腰邀摇遥咬药要耀椰噎爷野业叶页夜液医衣依伊姨移遗胰疑已倚椅乙以矣义亿忆议艺役译易异益谊意溢毅鹰英迎盈莹营蝇硬用优忧幽悠尤由油游友有又幼右诱于余鱼愚愉羽雨宇语预玉遇御愈喻寓育誉域欲峪冤元员园原圆援缘远怨院约月钥悦跃越云匀陨运晕韵孕押鸦淹艳央娱狱音',
    'z': '帀匝杂砸灾哉栽宰载再仔在咱暂赞脏葬遭糟早枣蚤澡躁造皂噪燥灶贼怎曾增赠扎喳渣札炸摘宅窄债沾斩崭展战占站张章彰掌丈仗账障胀招昭找沼照爪遮折哲者这浙针侦珍枕诊阵振震镇争征正挣整睁拯政证帧芝支吱汁枝知织肢脂蜘直植殖执值侄职止指纸旨至志制致智置中忠终钟肿种重仲宙舟州周洲轴肘昼皱骤朱诛株猪诸珠主柱助祝著注贮铸驻抓拽专砖转赚桩庄装壮状撞追准捉桌灼茁浊卓着孜咨姿资兹滋籽子姊自宗综棕踪总纵邹走奏揍租足卒族祖阻组钻嘴最罪醉尊遵昨左佐做作坐座眨帐真'
  };

  const lookup = {};
  for (const letter in groups) {
    const chars = groups[letter];
    for (let i = 0; i < chars.length; i++) {
      lookup[chars[i]] = letter;
    }
  }

  function getCharInitial(ch) {
    if (/^[a-zA-Z0-9]$/.test(ch)) return ch.toLowerCase();
    return lookup[ch] || '';
  }

  return {
    getInitials: function(str) {
      if (!str) return '';
      let result = '';
      for (let i = 0; i < str.length; i++) {
        const init = getCharInitial(str.charAt(i));
        if (init) result += init;
      }
      return result;
    },

    // 类似 ES 拼音分词匹配：返回匹配区间 [start, end] 或 null
    matchRange: function(text, keyword) {
      if (!text || !keyword) return null;
      const lowerText = text.toLowerCase();
      const lowerKey = keyword.toLowerCase().trim();
      if (!lowerKey) return null;

      // 1. 直接中英文字符串命中
      const directIdx = lowerText.indexOf(lowerKey);
      if (directIdx !== -1) {
        return [directIdx, directIdx + lowerKey.length - 1];
      }

      // 2. 首字母缩写连续匹配 (e.g. "wx" 匹配 "微信 Mac 版" 的第 0 到 1 个汉字)
      const textLen = text.length;
      const keyLen = lowerKey.length;

      for (let i = 0; i <= textLen - keyLen; i++) {
        let matched = true;
        let lastCharIdx = i;

        for (let j = 0; j < keyLen; j++) {
          const targetChar = text.charAt(i + j);
          const init = getCharInitial(targetChar);
          if (init !== lowerKey.charAt(j)) {
            matched = false;
            break;
          }
          lastCharIdx = i + j;
        }

        if (matched) {
          return [i, lastCharIdx];
        }
      }

      // 3. 核心官方简称定向扩展匹配
      if ((lowerKey === 'wyy' || lowerKey === 'wyyyy') && lowerText.includes('网易云')) {
        const wyIdx = lowerText.indexOf('网易云');
        return [wyIdx, wyIdx + 2];
      }
      if (lowerKey === 'wx' && lowerText.includes('微信')) {
        const wxIdx = lowerText.indexOf('微信');
        return [wxIdx, wxIdx + 1];
      }
      if (lowerKey === 'qywx' && lowerText.includes('企业微信')) {
        const qyIdx = lowerText.indexOf('企业微信');
        return [qyIdx, qyIdx + 3];
      }
      if (lowerKey === 'txhy' && lowerText.includes('腾讯会议')) {
        const txIdx = lowerText.indexOf('腾讯会议');
        return [txIdx, txIdx + 3];
      }
      if (lowerKey === 'txsp' && lowerText.includes('腾讯视频')) {
        const txIdx = lowerText.indexOf('腾讯视频');
        return [txIdx, txIdx + 3];
      }
      if (lowerKey === 'llq' && lowerText.includes('浏览器')) {
        const llqIdx = lowerText.indexOf('浏览器');
        return [llqIdx, llqIdx + 2];
      }

      return null;
    },

    // 判断是否匹配
    match: function(text, keyword) {
      return this.matchRange(text, keyword) !== null;
    },

    // 动态字符高亮渲染 (安全转义后包裹高亮，杜绝 XSS)
    highlight: function(text, keyword) {
      if (!text) return '';
      const raw = String(text);
      if (!keyword || !keyword.trim()) return escapeHtml(raw);

      const range = this.matchRange(raw, keyword);
      if (!range) return escapeHtml(raw);

      const [start, end] = range;
      const before = escapeHtml(raw.substring(0, start));
      const matched = escapeHtml(raw.substring(start, end + 1));
      const after = escapeHtml(raw.substring(end + 1));

      return `${before}<span class="search-highlight" style="color: var(--color-primary); background: rgba(59, 130, 246, 0.15); border-radius: 3px; padding: 0 2px; font-weight: 700;">${matched}</span>${after}`;
    }
  };
})();
