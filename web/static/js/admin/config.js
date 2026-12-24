// SoftWeb Admin Visual System Config & Cron Schedule Module

async function loadSystemConfig() {
  try {
    const res = await fetchAPI('/api/v1/admin/config');
    const c = res.data;
    if (!c) return;

    applyCronToUI(c.sync?.cron || '0 2 * * *');
    if (document.getElementById('cfgSyncConcurrency')) document.getElementById('cfgSyncConcurrency').value = c.sync?.concurrency || 3;
    if (document.getElementById('cfgSyncKeepVersions')) document.getElementById('cfgSyncKeepVersions').value = c.sync?.keep_versions_default || 2;
    if (document.getElementById('cfgSyncProxy')) document.getElementById('cfgSyncProxy').value = c.sync?.proxy || '';

    if (document.getElementById('cfgSourceSoft360')) document.getElementById('cfgSourceSoft360').checked = !!c.sources?.soft360?.enabled;
    if (document.getElementById('cfgSourceQQSoft')) document.getElementById('cfgSourceQQSoft').checked = !!c.sources?.qq_soft?.enabled;
    if (document.getElementById('cfgSourceWinget')) document.getElementById('cfgSourceWinget').checked = !!c.sources?.winget?.enabled;
    if (document.getElementById('cfgWingetAPIURL')) document.getElementById('cfgWingetAPIURL').value = c.sources?.winget?.api_url || '';
    if (document.getElementById('cfgSourceBrewCask')) document.getElementById('cfgSourceBrewCask').checked = !!c.sources?.brew_cask?.enabled;
    if (document.getElementById('cfgBrewArchPolicy')) document.getElementById('cfgBrewArchPolicy').value = c.sources?.brew_cask?.arch_policy || 'both';

    const visiblePlats = Array.isArray(c.portal?.visible_platforms) ? c.portal.visible_platforms : ['Windows', 'macOS'];
    if (document.getElementById('cfgPortalWin')) document.getElementById('cfgPortalWin').checked = visiblePlats.includes('Windows');
    if (document.getElementById('cfgPortalMac')) document.getElementById('cfgPortalMac').checked = visiblePlats.includes('macOS');
    if (document.getElementById('cfgPortalLinux')) document.getElementById('cfgPortalLinux').checked = visiblePlats.includes('Linux');
    if (document.getElementById('cfgPortalDisplayVersions')) {
      const limitVal = c.portal?.display_versions_limit;
      document.getElementById('cfgPortalDisplayVersions').value = (limitVal !== undefined && limitVal !== null) ? limitVal : 3;
    }

    if (document.getElementById('cfgNotifyWeCom')) document.getElementById('cfgNotifyWeCom').value = c.notify?.wecom_webhook || '';
    if (document.getElementById('cfgNotifyDingTalk')) document.getElementById('cfgNotifyDingTalk').value = c.notify?.dingtalk_webhook || '';
  } catch (err) {
    showToast('获取系统配置失败: ' + err.message, 'error');
  }
}

function onCronTimePartInput(el, maxVal) {
  if (!el) return;
  const digits = el.value.replace(/\D/g, '').slice(0, 2);
  if (el.value !== digits) el.value = digits;
  syncCronFromUI();
}

function onCronTimePartBlur(el, maxVal) {
  if (!el) return;
  let num = parseInt(el.value, 10);
  if (Number.isNaN(num) || num < 0) num = 0;
  if (num > maxVal) num = maxVal;
  el.value = String(num).padStart(2, '0');
  syncCronFromUI();
}

function updateCronControlVisibility(mode) {
  const weeklyWrap = document.getElementById('cfgCronWeeklyWrap');
  const timeWrap = document.getElementById('cfgCronTimeWrap');
  const hourlyWrap = document.getElementById('cfgCronHourlyWrap');
  const minuteWrap = document.getElementById('cfgCronMinuteWrap');
  const customWrap = document.getElementById('cfgCronCustomWrap');

  if (weeklyWrap) weeklyWrap.style.display = mode === 'weekly' ? 'flex' : 'none';
  if (timeWrap) timeWrap.style.display = (mode === 'daily' || mode === 'weekly') ? 'flex' : 'none';
  if (hourlyWrap) hourlyWrap.style.display = mode === 'hourly' ? 'flex' : 'none';
  if (minuteWrap) minuteWrap.style.display = mode === 'minutes' ? 'flex' : 'none';
  if (customWrap) customWrap.style.display = mode === 'custom' ? 'flex' : 'none';
}

function onCronModeChange() {
  const mode = document.getElementById('cfgCronMode')?.value || 'daily';
  updateCronControlVisibility(mode);
  if (mode !== 'custom') {
    syncCronFromUI();
  } else {
    updateCronHumanPreview();
  }
}

function syncCronFromUI() {
  const mode = document.getElementById('cfgCronMode')?.value || 'daily';
  const cronInput = document.getElementById('cfgSyncCron');
  if (!cronInput) return;

  let expr = '0 2 * * *';
  if (mode === 'daily') {
    const h = Math.min(23, Math.max(0, parseInt(document.getElementById('cfgCronHour')?.value, 10) || 0));
    const m = Math.min(59, Math.max(0, parseInt(document.getElementById('cfgCronMinute')?.value, 10) || 0));
    expr = `${m} ${h} * * *`;
  } else if (mode === 'weekly') {
    const w = document.getElementById('cfgCronWeekday')?.value ?? '1';
    const h = Math.min(23, Math.max(0, parseInt(document.getElementById('cfgCronHour')?.value, 10) || 0));
    const m = Math.min(59, Math.max(0, parseInt(document.getElementById('cfgCronMinute')?.value, 10) || 0));
    expr = `${m} ${h} * * ${w}`;
  } else if (mode === 'hourly') {
    const step = parseInt(document.getElementById('cfgCronHourStep')?.value, 10) || 4;
    expr = step === 1 ? '0 * * * *' : `0 */${step} * * *`;
  } else if (mode === 'minutes') {
    const step = parseInt(document.getElementById('cfgCronMinuteStep')?.value, 10) || 30;
    expr = `*/${step} * * * *`;
  } else {
    expr = cronInput.value.trim() || '0 2 * * *';
  }

  cronInput.value = expr;
  updateCronHumanPreview();
}

function applyCronToUI(expr) {
  const raw = (expr || '0 2 * * *').trim();
  const cronInput = document.getElementById('cfgSyncCron');
  const modeSel = document.getElementById('cfgCronMode');
  if (cronInput) cronInput.value = raw;

  const parts = raw.split(/\s+/);
  let matchedMode = 'custom';

  if (parts.length === 5) {
    const [min, hour, dom, mon, dow] = parts;
    const isNum = v => /^\d+$/.test(v);

    if (isNum(min) && isNum(hour) && dom === '*' && mon === '*' && dow === '*') {
      matchedMode = 'daily';
      document.getElementById('cfgCronHour').value = String(Math.min(23, Math.max(0, parseInt(hour, 10)))).padStart(2, '0');
      document.getElementById('cfgCronMinute').value = String(Math.min(59, Math.max(0, parseInt(min, 10)))).padStart(2, '0');
    } else if (isNum(min) && isNum(hour) && dom === '*' && mon === '*' && /^[0-7]$/.test(dow)) {
      matchedMode = 'weekly';
      const normalizedDow = dow === '7' ? '0' : dow;
      document.getElementById('cfgCronWeekday').value = normalizedDow;
      document.getElementById('cfgCronHour').value = String(Math.min(23, Math.max(0, parseInt(hour, 10)))).padStart(2, '0');
      document.getElementById('cfgCronMinute').value = String(Math.min(59, Math.max(0, parseInt(min, 10)))).padStart(2, '0');
    } else if (min === '0' && (hour === '*' || /^\*\/(1|2|4|6|8|12)$/.test(hour)) && dom === '*' && mon === '*' && dow === '*') {
      matchedMode = 'hourly';
      const step = hour === '*' ? '1' : hour.split('/')[1];
      document.getElementById('cfgCronHourStep').value = step;
    } else if (/^\*\/(10|15|20|30)$/.test(min) && hour === '*' && dom === '*' && mon === '*' && dow === '*') {
      matchedMode = 'minutes';
      document.getElementById('cfgCronMinuteStep').value = min.split('/')[1];
    }
  }

  if (modeSel) modeSel.value = matchedMode;
  updateCronControlVisibility(matchedMode);
  updateCronHumanPreview();
}

function updateCronHumanPreview() {
  const iconEl = document.getElementById('cfgCronPreviewIcon');
  const prefixEl = document.getElementById('cfgCronPreviewPrefix');
  const timeEl = document.getElementById('cfgCronPreviewTime');
  const suffixEl = document.getElementById('cfgCronPreviewSuffix');
  if (!prefixEl || !timeEl || !suffixEl) return;

  const mode = document.getElementById('cfgCronMode')?.value || 'daily';
  const pad = n => String(n).padStart(2, '0');
  const weekNames = { '0': '周日', '1': '周一', '2': '周二', '3': '周三', '4': '周四', '5': '周五', '6': '周六' };

  if (mode === 'daily') {
    const h = Math.min(23, Math.max(0, parseInt(document.getElementById('cfgCronHour')?.value, 10) || 0));
    const m = Math.min(59, Math.max(0, parseInt(document.getElementById('cfgCronMinute')?.value, 10) || 0));
    if (iconEl) iconEl.textContent = '✅';
    if (prefixEl.textContent !== '系统将在 每天') prefixEl.textContent = '系统将在 每天';
    timeEl.style.display = 'inline-block';
    const nextTime = `${pad(h)}:${pad(m)}`;
    if (timeEl.textContent !== nextTime) timeEl.textContent = nextTime;
    if (suffixEl.textContent !== '自动检查更新并下载最新版') suffixEl.textContent = '自动检查更新并下载最新版';
  } else if (mode === 'weekly') {
    const w = document.getElementById('cfgCronWeekday')?.value ?? '1';
    const h = Math.min(23, Math.max(0, parseInt(document.getElementById('cfgCronHour')?.value, 10) || 0));
    const m = Math.min(59, Math.max(0, parseInt(document.getElementById('cfgCronMinute')?.value, 10) || 0));
    if (iconEl) iconEl.textContent = '✅';
    const nextPrefix = `系统将在 每${weekNames[w] || '周一'}`;
    if (prefixEl.textContent !== nextPrefix) prefixEl.textContent = nextPrefix;
    timeEl.style.display = 'inline-block';
    const nextTime = `${pad(h)}:${pad(m)}`;
    if (timeEl.textContent !== nextTime) timeEl.textContent = nextTime;
    if (suffixEl.textContent !== '自动检查更新并下载最新版') suffixEl.textContent = '自动检查更新并下载最新版';
  } else if (mode === 'hourly') {
    const step = document.getElementById('cfgCronHourStep')?.value || '4';
    if (iconEl) iconEl.textContent = '✅';
    prefixEl.textContent = `系统将在 每隔 ${step} 小时整点`;
    timeEl.style.display = 'none';
    suffixEl.textContent = '自动检查更新并下载最新版';
  } else if (mode === 'minutes') {
    const step = document.getElementById('cfgCronMinuteStep')?.value || '30';
    if (iconEl) iconEl.textContent = '✅';
    prefixEl.textContent = `系统将在 每隔 ${step} 分钟`;
    timeEl.style.display = 'none';
    suffixEl.textContent = '自动检查更新并下载最新版';
  } else {
    const expr = document.getElementById('cfgSyncCron')?.value.trim() || '0 2 * * *';
    if (iconEl) iconEl.textContent = '⚙️';
    prefixEl.textContent = `当前使用高级自定义规则 (${expr})`;
    timeEl.style.display = 'none';
    suffixEl.textContent = '自动巡检';
  }
}

async function saveSystemConfig(e) {
  if (e) e.preventDefault();

  const mode = document.getElementById('cfgCronMode')?.value || 'daily';
  if (mode !== 'custom') {
    syncCronFromUI();
  }
  const cron = document.getElementById('cfgSyncCron')?.value.trim() || '0 2 * * *';
  if (mode === 'custom' && cron.split(/\s+/).length !== 5) {
    switchConfigSubTab('sync');
    showToast('自定义规则需要包含 5 段有效字段（例如: 0 2 * * *）', 'error');
    return;
  }
  const concurrencyEl = document.getElementById('cfgSyncConcurrency');
  const concurrency = parseInt(concurrencyEl?.value, 10);
  if (Number.isNaN(concurrency) || concurrency < 1 || concurrency > 10) {
    switchConfigSubTab('sync');
    concurrencyEl?.focus();
    showToast('最大下载并发协程数请填写 1~10 之间的整数', 'error');
    return;
  }

  const keepVersionsEl = document.getElementById('cfgSyncKeepVersions');
  const keepVersions = parseInt(keepVersionsEl?.value, 10);
  if (Number.isNaN(keepVersions) || keepVersions < 1 || keepVersions > 100) {
    switchConfigSubTab('sync');
    keepVersionsEl?.focus();
    showToast('历史版本默认保留数请填写 1~100 之间的整数', 'error');
    return;
  }
  const proxy = document.getElementById('cfgSyncProxy')?.value.trim() || '';

  const sourceSoft360 = document.getElementById('cfgSourceSoft360')?.checked || false;
  const sourceQQSoft = document.getElementById('cfgSourceQQSoft')?.checked || false;
  const sourceWinget = document.getElementById('cfgSourceWinget')?.checked || false;
  const wingetAPIURL = document.getElementById('cfgWingetAPIURL')?.value.trim() || '';
  const sourceBrewCask = document.getElementById('cfgSourceBrewCask')?.checked || false;
  const brewArchPolicy = document.getElementById('cfgBrewArchPolicy')?.value || 'both';

  const visiblePlatforms = [];
  if (document.getElementById('cfgPortalWin')?.checked) visiblePlatforms.push('Windows');
  if (document.getElementById('cfgPortalMac')?.checked) visiblePlatforms.push('macOS');
  if (document.getElementById('cfgPortalLinux')?.checked) visiblePlatforms.push('Linux');

  const displayLimitEl = document.getElementById('cfgPortalDisplayVersions');
  const displayLimitRaw = parseInt(displayLimitEl?.value, 10);
  if (Number.isNaN(displayLimitRaw) || displayLimitRaw < 0 || displayLimitRaw > 100) {
    switchConfigSubTab('portal');
    displayLimitEl?.focus();
    showToast('前台详情页展示版本数请填写 0~100 之间的整数', 'error');
    return;
  }
  const displayVersionsLimit = displayLimitRaw;

  const wecom = document.getElementById('cfgNotifyWeCom')?.value.trim() || '';
  const dingtalk = document.getElementById('cfgNotifyDingTalk')?.value.trim() || '';

  const payload = {
    sync: {
      cron: cron,
      concurrency: concurrency,
      keep_versions_default: keepVersions,
      proxy: proxy
    },
    sources: {
      soft360: { enabled: sourceSoft360 },
      qq_soft: { enabled: sourceQQSoft },
      winget: { enabled: sourceWinget, api_url: wingetAPIURL },
      brew_cask: { enabled: sourceBrewCask, arch_policy: brewArchPolicy }
    },
    portal: {
      visible_platforms: visiblePlatforms,
      display_versions_limit: displayVersionsLimit
    },
    notify: {
      wecom_webhook: wecom,
      dingtalk_webhook: dingtalk
    }
  };

  try {
    const res = await fetchAPI('/api/v1/admin/config', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload)
    });

    showToast(res.msg || '系统配置已保存并立即生效！', 'success');
    adminRetentionConfig.keepVersionsDefault = keepVersions;
    adminRetentionConfig.displayVersionsLimit = displayVersionsLimit;
    await refreshSourceFiltersUI();
  } catch (err) {
    showToast('保存配置失败: ' + err.message, 'error');
  }
}

