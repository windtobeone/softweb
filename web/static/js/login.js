// SoftWeb Admin Login Page Script

function showErrorAlert(msg) {
  const alert = document.getElementById('errorAlert');
  const alertMsg = document.getElementById('errorAlertMsg');
  if (alertMsg) alertMsg.innerText = msg;
  if (alert) alert.style.display = 'flex';
  const passEl = document.getElementById('password');
  if (passEl) {
    passEl.value = '';
    passEl.focus();
  }
}

function hideErrorAlert() {
  const alert = document.getElementById('errorAlert');
  if (alert && alert.style.display !== 'none') {
    alert.style.display = 'none';
  }
}

async function handleLogin(e) {
  e.preventDefault();
  hideErrorAlert();
  const btn = document.getElementById('loginBtn');
  const username = document.getElementById('username').value.trim();
  const password = document.getElementById('password').value;

  btn.disabled = true;
  btn.innerText = '正在验证...';

  try {
    await fetchAPI('/api/v1/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, password })
    });

    try { localStorage.removeItem('softweb_token'); } catch (_) {}

    showToast('登录成功，正在跳转...', 'success');
    setTimeout(() => {
      window.location.href = '/admin.html';
    }, 400);
  } catch (err) {
    showErrorAlert(err.message || '用户名或密码错误');
    btn.disabled = false;
    btn.innerText = '立即登录';
  }
}

document.addEventListener('DOMContentLoaded', () => {
  const themeBtn = document.getElementById('loginThemeBtn');
  if (themeBtn) themeBtn.addEventListener('click', toggleTheme);

  const form = document.getElementById('loginForm');
  if (form) form.addEventListener('submit', handleLogin);

  const userEl = document.getElementById('username');
  if (userEl) userEl.addEventListener('input', hideErrorAlert);

  const passEl = document.getElementById('password');
  if (passEl) passEl.addEventListener('input', hideErrorAlert);
});

